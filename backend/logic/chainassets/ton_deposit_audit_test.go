package chainassets

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

type tonAuditSample struct {
	Quote                                            DepositPreview
	UserSignature, OrderSignature, PlatformSignature string
	Evidence                                         struct {
		Parent struct{ Transactions []struct{ Hash string } }
		Trace  struct {
			Traces []struct {
				Transactions map[string]struct{ Account, Hash string }
			}
		}
	}
}

func loadTONAuditSample(t *testing.T, name string) tonAuditSample {
	t.Helper()
	raw, err := os.ReadFile("../chainreceipt/testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var f tonAuditSample
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestTONAuthorizationAudit(t *testing.T) {
	f := loadTONAuditSample(t, "ton-self-deposit-credit")
	raw, err := os.ReadFile("testdata/ton-deposit-payer-history.json")
	if err != nil {
		t.Fatal(err)
	}
	var capture struct {
		Payment, JettonPayment []byte
		OpeningHistory         [][]byte
	}
	if err = json.Unmarshal(raw, &capture); err != nil {
		t.Fatal(err)
	}
	// These are two consecutive real transactions from the start of the payer's
	// history. Place their cursor at a simulated post-expiry account snapshot.
	type record struct {
		tonAuditTx
		id tonAuditTxID
	}
	parse := func(b []byte) record {
		c, err := cell.FromBOC(b)
		if err != nil {
			t.Fatal(err)
		}
		var tx tlb.Transaction
		if err = tlb.LoadFromCell(&tx, c.BeginParse()); err != nil {
			t.Fatal(err)
		}
		return record{tonAuditTx{b}, tonAuditTxID{Hash: c.Hash(), LT: tx.LT}}
	}
	first, last := parse(capture.OpeningHistory[0]), parse(capture.OpeningHistory[1])
	for _, scenario := range []string{"unused", "truncated", "wrong predecessor", "damaged BOC", "wrong snapshot", "before expiry", "RPC failure", "seen in partial history"} {
		t.Run(scenario, func(t *testing.T) {
			root := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
			file := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32))
			master := tonAuditBlock{Workchain: -1, Shard: "-9223372036854775808", Seqno: 111, Root: root, File: file}
			shard := tonAuditBlock{Workchain: 0, Shard: master.Shard, Seqno: 222, Root: file, File: root}
			head := first
			if scenario == "seen in partial history" {
				head = parse(capture.Payment)
			}
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method != http.MethodGet {
					t.Error("unexpected write", req.Method)
				}
				query := req.URL.Query()
				var result any
				switch req.URL.Path {
				case "/api/v2/getMasterchainInfo":
					result = map[string]any{"init": map[string]string{"root_hash": TONTestnetZeroState}, "last": master}
				case "/api/v2/lookupBlock":
					if query.Get("unixtime") == "" || query.Get("workchain") != "-1" {
						t.Error("wrong checkpoint lookup")
					}
					result = master
				case "/api/v2/getShards":
					if query.Get("seqno") != "111" {
						t.Error("unpinned shard list")
					}
					result = map[string]any{"shards": []tonAuditBlock{shard}}
				case "/api/v2/getBlockHeader":
					if query.Get("root_hash") != shard.Root || query.Get("file_hash") != shard.File {
						t.Error("unpinned header")
					}
					at := f.Quote.TON.ValidUntil
					if scenario == "before expiry" {
						at--
					}
					result = map[string]any{"id": shard, "global_id": -3, "gen_utime": at, "end_lt": strconv.FormatUint(head.id.LT+1, 10)}
				case "/api/v2/getAddressInformation":
					if query.Get("address") != f.Quote.WalletAddress || query.Get("seqno") != "111" {
						t.Error("wrong payer snapshot")
					}
					pin := master
					if scenario == "wrong snapshot" {
						pin.Root = file
					}
					result = map[string]any{"block_id": pin, "last_transaction_id": head.id}
				case "/api/v2/getTransactions":
					requests++
					if query.Get("address") != f.Quote.WalletAddress || query.Get("archival") != "true" {
						t.Error("wrong history lookup")
					}
					if scenario == "RPC failure" {
						http.Error(w, "archive unavailable", 503)
						return
					}
					if requests == 1 {
						if query.Get("hash") != base64.StdEncoding.EncodeToString(head.id.Hash) {
							t.Error("wrong initial cursor")
						}
						result = []tonAuditTx{head.tonAuditTx}
					} else {
						if requests > 2 {
							t.Error("retried past missing history")
							http.Error(w, "unexpected", 400)
							return
						}
						switch scenario {
						case "seen in partial history", "truncated":
							result = []tonAuditTx{}
						case "wrong predecessor":
							result = []tonAuditTx{head.tonAuditTx}
						case "damaged BOC":
							result = []tonAuditTx{{Data: []byte{0}}}
						default:
							if query.Get("lt") != strconv.FormatUint(last.id.LT, 10) || query.Get("hash") != base64.StdEncoding.EncodeToString(last.id.Hash) {
								t.Error("wrong continuation cursor")
							}
							result = []tonAuditTx{last.tonAuditTx}
						}
					}
				default:
					t.Error(req.URL.Path)
					http.NotFound(w, req)
					return
				}
				json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
			}))
			defer server.Close()
			service, err := New(Config{Timeout: time.Second, Networks: []Endpoint{{Network: TONTestnet, URL: server.URL, APIKey: "test"}}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer service.Close()
			report, err := service.AuditTONDepositAuthorization(context.Background(), f.Quote, f.UserSignature, f.OrderSignature)
			switch scenario {
			case "unused":
				if err != nil || report.Status != TONAuthorizationUnused || !report.Complete || report.Checked != 2 || len(report.Matches) != 0 {
					t.Fatal(report, err)
				}
			case "before expiry", "truncated":
				if err != nil || report.Status != TONAuthorizationUnknown || report.Complete {
					t.Fatal(report, err)
				}
			case "seen in partial history":
				if err != nil || report.Status != TONAuthorizationSeen || report.Complete || len(report.Matches) != 1 || !report.Matches[0].PaymentForwarded {
					t.Fatal(report, err)
				}
				// Indexed hash of the corresponding payer output in the archived receipt.
				if report.Matches[0].PaymentMessageHash != "2adfda94f468e89d5f8857a7dfa05a0c0b2cfc5b905329fa6f0fd06b6bffbaa0" {
					t.Fatal("incorrect original outgoing message hash", report.Matches[0])
				}
			default:
				if err == nil || report.Status == TONAuthorizationUnused {
					t.Fatal("accepted inconsistent archive", report, err)
				}
			}
		})
	}
	for _, sample := range []struct {
		name                                  string
		payment                               []byte
		fee, jettonForward, attached, surplus uint64
	}{
		{"ton-self-deposit-credit", capture.Payment, 422413, 0, 3000000, 2577587},
		{"ton-self-deposit-jetton-repeat", capture.JettonPayment, 473350, 50000000, 53000000, 2526650},
	} {
		t.Run(sample.name+"/relay funding", func(t *testing.T) {
			f := loadTONAuditSample(t, sample.name)
			r, err := f.Quote.BindTONDeposit(f.UserSignature, f.OrderSignature)
			if err != nil {
				t.Fatal(err)
			}
			c, err := cell.FromBOC(sample.payment)
			if err != nil {
				t.Fatal(err)
			}
			var tx tlb.Transaction
			if err := tlb.LoadFromCell(&tx, c.BeginParse()); err != nil {
				t.Fatal(err)
			}
			check := func(attached, surplus, contribution uint64) {
				t.Helper()
				m, err := tonAuthorizationMatch(r, address.MustParseRawAddr(r.Sender), &tx, c.Hash())
				want := TONW5Funding{
					AttachedNano: strconv.FormatUint(attached, 10), JettonForwardNano: strconv.FormatUint(sample.jettonForward, 10),
					ExecutionFeeNano: strconv.FormatUint(sample.fee, 10), SurplusNano: strconv.FormatUint(surplus, 10),
					WalletContributionNano: strconv.FormatUint(contribution, 10),
				}
				if err != nil || m == nil || m.W5Funding == nil || *m.W5Funding != want {
					t.Fatalf("expected %+v, got %+v: %v", want, m, err)
				}
			}
			check(sample.attached, sample.surplus, 0)
			// Another relay can send the same signed action with different funds.
			tx.IO.In.AsInternal().Amount = tlb.FromNanoTONU(sample.jettonForward + sample.fee)
			check(sample.jettonForward+sample.fee, 0, 0)
			tx.IO.In.AsInternal().Amount = tlb.FromNanoTONU(0)
			check(0, 0, sample.jettonForward+sample.fee)
		})
	}
	t.Run("same signed body delivered by another relay", func(t *testing.T) {
		r, err := f.Quote.BindTONDeposit(f.UserSignature, f.OrderSignature)
		if err != nil {
			t.Fatal(err)
		}
		c, err := cell.FromBOC(capture.Payment)
		if err != nil {
			t.Fatal(err)
		}
		var tx tlb.Transaction
		if err = tlb.LoadFromCell(&tx, c.BeginParse()); err != nil {
			t.Fatal(err)
		}
		// Change only the incoming envelope of this decoded test transaction.
		// Its signed action and payer-to-recipient message remain the archived ones.
		other := address.NewAddress(0, 0, bytes.Repeat([]byte{9}, 32))
		tx.IO.In.AsInternal().SrcAddr = other
		m, err := tonAuthorizationMatch(r, address.MustParseRawAddr(r.Sender), &tx, c.Hash())
		if err != nil || m == nil || !m.PaymentForwarded || m.RelayAddress != other.StringRaw() {
			t.Fatal(m, err)
		}
		tx.IO.Out = nil
		m, err = tonAuthorizationMatch(r, address.MustParseRawAddr(r.Sender), &tx, c.Hash())
		if err != nil || m == nil || m.PaymentForwarded || m.W5Funding != nil {
			t.Fatal("delivery alone cannot establish payment", m, err)
		}
	})
}
