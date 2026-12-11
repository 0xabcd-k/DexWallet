package chainassets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/mr-tron/base58"
)

func TestScanCombinedSolExpiry(t *testing.T) {
	const start, height, valid = 1000, 2000, 2150
	hash := func(slot int64) string {
		b := sha256.Sum256([]byte(strconv.FormatInt(slot, 10)))
		return base58.Encode(b[:])
	}
	id := base58.Encode(bytes.Repeat([]byte{7}, 64))
	for _, problem := range []string{"", "still valid", "short window", "wrong anchor", "short page", "wrong parent", "wrong hash", "wrong height", "no signatures", "bad signature", "original at last valid height", "hash still executable", "stale validity bank"} {
		t.Run("history/"+problem, func(t *testing.T) {
			s := service(t, SolanaDevnet, func(w http.ResponseWriter, r *http.Request) {
				method, params := rpcInput(t, r)
				switch method {
				case "getGenesisHash":
					rpcResult(w, "EtWTRABZaYq6iMfeYKouRu166VU2xqa1wcaWoxPkrZBG")
				case "isBlockhashValid":
					var conf struct {
						Commitment     string
						MinContextSlot int64
					}
					if json.Unmarshal(params[1], &conf) != nil || conf.Commitment != "finalized" || conf.MinContextSlot != start+302 {
						t.Error("invalid expiry check")
					}
					bank := conf.MinContextSlot
					if problem == "stale validity bank" {
						bank--
					}
					rpcResult(w, map[string]any{"context": map[string]int64{"slot": bank}, "value": problem == "hash still executable"})
				case "getBlockHeight":
					if problem == "still valid" {
						rpcResult(w, valid)
					} else {
						rpcResult(w, valid+1)
					}
				case "getBlocksWithLimit":
					var from, count int64
					if json.Unmarshal(params[0], &from) != nil || json.Unmarshal(params[1], &count) != nil {
						t.Error("page parameters")
						return
					}
					if problem == "short page" {
						count--
					}
					// Odd slots were skipped. Every produced block has a verifiable parent.
					var page []int64
					for i := int64(0); i < count; i++ {
						page = append(page, from+1+i*2)
					}
					rpcResult(w, page)
				case "getBlock":
					var slot int64
					var options struct{ Commitment, TransactionDetails string }
					if json.Unmarshal(params[0], &slot) != nil || json.Unmarshal(params[1], &options) != nil || options.Commitment != "finalized" || options.TransactionDetails != "signatures" {
						t.Error("block parameters")
						return
					}
					b := solExpiryBlock{BlockHeight: height + (slot-start)/2, ParentSlot: slot - 2, Blockhash: hash(slot), PreviousBlockhash: hash(slot - 2), Signatures: []string{}}
					if slot == start && problem == "wrong anchor" {
						b.Blockhash = hash(slot + 1)
					}
					if slot == start+4 {
						switch problem {
						case "wrong parent":
							b.ParentSlot--
						case "wrong hash":
							b.PreviousBlockhash = hash(slot)
						case "wrong height":
							b.BlockHeight++
						case "no signatures":
							b.Signatures = nil
						case "bad signature":
							b.Signatures = []string{"truncated"}
						}
					}
					if b.BlockHeight == valid && problem == "original at last valid height" {
						b.Signatures = []string{id}
					}
					rpcResult(w, b)
				default:
					t.Error(method)
				}
			})
			last := int64(valid)
			if problem == "short window" {
				last--
			}
			var scan SolExpiryScan
			for page := 0; page <= 20; page++ {
				next, err := s.ScanCombinedSolExpiry(context.Background(), id, hash(start), start, last, scan)
				if err != nil {
					if problem == "" || next != scan {
						t.Fatal("lost prior checkpoint or rejected valid history", err)
					}
					return
				}
				if next.Complete() {
					if problem != "" || next.StartHeight != height || next.CheckedSlot != start+302 || next.CheckedHeight != valid+1 {
						t.Fatalf("unsafe/incomplete proof %+v", next)
					}
					if next.Matches(id, hash(start+1), start, last) || next.Matches(id, hash(start), start, last+1) {
						t.Fatal("reused another window")
					}
					return
				}
				if next.CheckedHeight <= scan.CheckedHeight {
					t.Fatal("no progress")
				}
				scan = next
			}
			t.Fatalf("unterminated scan %q", problem)
		})
	}
}
