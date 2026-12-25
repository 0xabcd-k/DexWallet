package chainassets

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/shopspring/decimal"
)

func TestSolWithdrawalQuotesNetTransferAndChecksRent(t *testing.T) {
	const budget = 50_000_000
	const fee = 5_000
	const rent = 890_880
	for _, tc := range []struct {
		name                         string
		treasury, finalFee           uint64
		destinationOccupied, success bool
	}{
		{"new wallet", budget + rent, fee, false, true},
		{"treasury below rent floor", budget + rent - 1, fee, false, false},
		{"destination owned by another program", budget + rent, fee, true, false},
		{"network fee changed", budget + rent, fee + 1, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 0
			s := service(t, SolanaDevnet, func(w http.ResponseWriter, r *http.Request) {
				method, params := rpcInput(t, r)
				switch method {
				case "getGenesisHash":
					rpcResult(w, "EtWTRABZaYq6iMfeYKouRu166VU2xqa1wcaWoxPkrZBG")
				case "getLatestBlockhash":
					rpcResult(w, map[string]any{"value": SolanaBlock{depositBlockhash, 123456}})
				case "getFeeForMessage":
					var msg []byte
					if json.Unmarshal(params[0], &msg) != nil || len(msg) < 8 {
						t.Error("missing transfer amount")
						return
					}
					amount := binary.LittleEndian.Uint64(msg[len(msg)-8:])
					networkFee := uint64(fee)
					if n == 0 && amount != budget || n == 1 && amount != budget-fee || n > 1 {
						t.Errorf("unexpected transfer amount %d at step %d", amount, n)
					}
					if n == 1 {
						networkFee = tc.finalFee
					}
					n++
					rpcResult(w, map[string]any{"context": map[string]int{"slot": 100}, "value": networkFee})
				case "getMultipleAccounts":
					treasury := map[string]any{"owner": solanaspl.SystemProgram, "executable": false, "space": 0, "lamports": tc.treasury}
					var dest any
					if tc.destinationOccupied {
						dest = map[string]any{"owner": devnetFeePayer, "executable": false, "space": 0, "lamports": rent}
					}
					rpcResult(w, map[string]any{"context": map[string]int{"slot": 100}, "value": []any{treasury, dest}})
				case "getMinimumBalanceForRentExemption":
					rpcResult(w, rent)
				default:
					t.Error(method)
				}
			}, func(c *Config) { c.DepositQuotes = solanaQuoteSheet() })
			q, err := s.QuoteSolWithdrawal(context.Background(), 7, devnetFeePayer, solOwner, decimal.NewFromInt(5))
			if (err == nil) != tc.success || tc.success && (q.FeeAtoms.String() != "5000" || q.NetAtoms.String() != "49995000") {
				t.Fatal(q, err)
			}
		})
	}
}

func TestTreasuryMoveKeepsSOLPrincipalAndRent(t *testing.T) {
	const amount = 1000000
	const fee = 5000
	const rent = 890880
	for _, available := range []int{amount + fee + rent, amount + fee + rent - 1} {
		s := service(t, SolanaDevnet, func(w http.ResponseWriter, r *http.Request) {
			method, params := rpcInput(t, r)
			reply := func(value any) { rpcResult(w, map[string]any{"context": map[string]int{"slot": 10}, "value": value}) }
			switch method {
			case "getGenesisHash":
				rpcResult(w, "EtWTRABZaYq6iMfeYKouRu166VU2xqa1wcaWoxPkrZBG")
			case "getLatestBlockhash":
				reply(SolanaBlock{depositBlockhash, 123456})
			case "getFeeForMessage":
				var msg []byte
				if json.Unmarshal(params[0], &msg) != nil || len(msg) < 8 || binary.LittleEndian.Uint64(msg[len(msg)-8:]) != amount {
					t.Error("changed internal principal")
				}
				reply(fee)
			case "getMultipleAccounts":
				reply([]any{map[string]any{"owner": solanaspl.SystemProgram, "executable": false, "space": 0, "lamports": available}, nil})
			case "getMinimumBalanceForRentExemption":
				rpcResult(w, rent)
			default:
				t.Error(method)
			}
		})
		gas, reserve, err := s.TreasuryMoveFees(context.Background(), SolanaDevnetSOL, devnetFeePayer, solOwner, "1000000")
		if available == amount+fee+rent {
			if err != nil || gas != fee || reserve != 0 {
				t.Fatal(gas, reserve, err)
			}
		} else if err == nil {
			t.Fatal("account rent spent")
		}
	}
}
