package chainassets

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestTONSurplusAccountLookup(t *testing.T) {
	sender := "0:" + strings.Repeat("ab", 32)
	body := []byte(strings.Repeat("x", 32))
	q := TONSurplusLookup{Sender: sender, Recipient: "0:" + strings.Repeat("d", 64), BodyHash: hex.EncodeToString(body), ValidUntil: 1000, AssetID: TONTestnetNative}
	const trace = `{"trace_id":"root","is_incomplete":false,"trace_info":{"trace_state":"complete","pending_messages":0,"transactions":2},"transactions":{
		"root":{"account":"%s","hash":"root","now":701,"in_msg":{"message_content":{"hash":"%s"}},"out_msgs":[{"hash":"payment"}]},
		"child":{"hash":"child","in_msg":{"hash":"payment"},"block_ref":{"workchain":0,"shard":"8000000000000000","seqno":77},"mc_block_seqno":88}}}`
	root, child := strings.Repeat("a", 64), strings.Repeat("b", 64)
	h := base64.StdEncoding.EncodeToString(body)
	match := fmt.Sprintf(trace, strings.ToUpper(sender), h)
	other := fmt.Sprintf(trace, sender, "wrong")
	foreign := fmt.Sprintf(trace, q.Recipient, h)

	for _, scenario := range []string{"second page", "unrelated", "duplicate", "index error", "stuck page", "changed hash", "pending", "unlinked", "outside window", "skipped"} {
		t.Run(scenario, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Error("unexpected write", r.Method, r.URL.Path)
				}
				query := r.URL.Query()
				switch r.URL.Path {
				case "/api/v2/getMasterchainInfo":
					fmt.Fprintf(w, `{"ok":true,"result":{"init":{"root_hash":"%s"}}}`, TONTestnetZeroState)
				case "/api/v3/traces":
					if query.Get("account") != sender || query.Get("start_utime") != "700" || query.Get("end_utime") != "1000" {
						t.Error("wrong sender or validity window", query)
					}
					limit, _ := strconv.Atoi(query.Get("limit"))
					offset, _ := strconv.Atoi(query.Get("offset"))
					if limit < 2 || offset > limit {
						http.Error(w, "unexpected pagination", http.StatusBadRequest)
						t.Error("unexpected page", query)
						return
					}
					rows := []string{match}
					switch scenario {
					case "second page", "duplicate", "index error", "stuck page":
						if offset == 0 || scenario == "stuck page" {
							rows = make([]string, limit)
							for i := range rows {
								rows[i] = other
							}
							if scenario == "duplicate" || scenario == "index error" {
								rows[0] = match
							}
						} else if scenario == "index error" {
							http.Error(w, "index unavailable", http.StatusInternalServerError)
							return
						}
					case "unrelated":
						rows = []string{other, foreign}
					case "pending":
						rows[0] = strings.Replace(match, `"pending_messages":0`, `"pending_messages":1`, 1)
					case "unlinked":
						rows[0] = strings.Replace(match, `"in_msg":{"hash":"payment"}`, `"in_msg":{"hash":"other"}`, 1)
					case "outside window":
						rows[0] = strings.Replace(match, `"now":701`, `"now":699`, 1)
					case "skipped":
						rows[0] = fmt.Sprintf(`{"trace_id":"root","is_incomplete":false,"trace_info":{"trace_state":"complete","pending_messages":0,"transactions":1},"transactions":{"root":{"account":"%s","hash":"root","now":701,"in_msg":{"message_content":{"hash":"%s"}},"out_msgs":[],"block_ref":{"workchain":0,"shard":"8000000000000000","seqno":77},"mc_block_seqno":88}}}`, sender, h)
					}
					page := strings.NewReplacer("root", root, "child", child).Replace(strings.Join(rows, ","))
					fmt.Fprintf(w, `{"traces":[%s]}`, page)
				case "/api/v3/transactions":
					hash := query.Get("hash")
					if hash != root && hash != child {
						t.Error("unexpected transaction", hash)
					}
					if scenario == "changed hash" {
						hash = child
					}
					fmt.Fprintf(w, `{"transactions":[{"hash":"%s","block_ref":{"workchain":0,"shard":"8000000000000000","seqno":77},"mc_block_seqno":88}]}`, hash)
				case "/api/v3/masterchainBlockShards":
					if query.Get("seqno") != "88" {
						t.Error("wrong block", query)
					}
					fmt.Fprint(w, `{"blocks":[{"workchain":0,"shard":"8000000000000000","seqno":77}]}`)
				default:
					t.Error("unexpected endpoint", r.URL.Path)
				}
			}))
			defer srv.Close()
			s, err := New(Config{Timeout: 3 * time.Second, Networks: []Endpoint{{Network: TONTestnet, URL: srv.URL, APIKey: "test"}}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			out, err := s.ReadTONSurplusEvidence(context.Background(), q)
			switch scenario {
			case "second page":
				var got struct{ Transactions []struct{ Hash string } }
				if err != nil || json.Unmarshal(out.Transaction, &got) != nil || len(got.Transactions) != 1 || got.Transactions[0].Hash != child || len(out.Block) == 0 {
					t.Fatal("missing delivery", err)
				}
			case "unrelated":
				if err != nil || string(out.Parent) != `{"transactions":[]}` || len(out.Transaction) != 0 {
					t.Fatal("associated unrelated transaction", err)
				}
			case "skipped":
				if err != nil || len(out.Parent) == 0 || len(out.Block) == 0 || len(out.Transaction) != 0 {
					t.Fatal("skipped transfer lost evidence", err)
				}
			default:
				if err == nil || len(out.Transaction) > 0 {
					t.Fatal("accepted incomplete or conflicting result")
				}
			}
		})
	}
}
