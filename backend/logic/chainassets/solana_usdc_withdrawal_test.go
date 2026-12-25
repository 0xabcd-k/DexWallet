package chainassets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/shopspring/decimal"
)

func TestUSDCWithdrawalPricesReceivingATA(t *testing.T) {
	checkWithdrawalATA(t, SolanaDevnetUSDC, DevnetUSDCMint)
}
func TestTestUSDTWithdrawalPricesReceivingATA(t *testing.T) {
	checkWithdrawalATA(t, SolanaDevnetTestUSDTPrefix+depositTestUSDTMint, depositTestUSDTMint)
}
func checkWithdrawalATA(t *testing.T, assetID, mint string) {
	t.Helper()
	for _, tc := range []struct {
		name             string
		existing         bool
		prefund, funding uint64
		net              uint64
	}{
		{"existing", true, 0, 0, 5101530}, {"missing", false, 0, 2000000, 4897448},
		{"partially funded PDA", false, 1000000, 1000000, 4999489}, {"fully funded PDA", false, 2100000, 0, 5101530},
	} {
		t.Run(tc.name, func(t *testing.T) {
			existing := tc.existing
			transfer, err := solanaspl.New(devnetFeePayer, solOwner, mint, "1", false)
			if err != nil {
				t.Fatal(err)
			}
			token := func(owner, atoms string) any {
				return map[string]any{"owner": solanaspl.Program, "data": map[string]any{"parsed": map[string]any{"type": "account", "info": map[string]any{"owner": owner, "mint": mint, "state": "initialized", "tokenAmount": map[string]any{"amount": atoms, "decimals": 6}}}}}
			}
			fees := 0
			s := service(t, SolanaDevnet, func(w http.ResponseWriter, r *http.Request) {
				method, p := rpcInput(t, r)
				reply := func(v any) { rpcResult(w, map[string]any{"context": map[string]int{"slot": 200}, "value": v}) }
				switch method {
				case "getGenesisHash":
					rpcResult(w, "EtWTRABZaYq6iMfeYKouRu166VU2xqa1wcaWoxPkrZBG")
				case "getLatestBlockhash":
					reply(SolanaBlock{depositBlockhash, 123456})
				case "getMultipleAccounts":
					var keys []string
					if json.Unmarshal(p[0], &keys) != nil || len(keys) != 2 {
						t.Error("account query")
						return
					}
					switch keys[0] {
					case transfer.SourceATA:
						if keys[1] != transfer.DestinationATA {
							t.Error("unexpected destination ATA")
						}
						var dest any
						if existing {
							dest = token(solOwner, "0")
						} else if tc.prefund != 0 {
							dest = map[string]any{"owner": solanaspl.SystemProgram, "executable": false, "space": 0, "lamports": tc.prefund}
						}
						reply([]any{token(devnetFeePayer, "6000000"), dest})
					case devnetFeePayer:
						reply([]any{map[string]any{"owner": solanaspl.SystemProgram, "executable": false, "space": 0, "lamports": 10000000}, nil})
					default:
						t.Error("unknown account query")
					}
				case "getMinimumBalanceForRentExemption":
					if string(p[0]) == "165" {
						rpcResult(w, 2000000)
						return
					}
					rpcResult(w, 890880)
				case "getFeeForMessage":
					var msg []byte
					exact := transfer
					exact.CreateATA = !existing
					if fees == 1 {
						exact.Amount = tc.net
					}
					want, _ := exact.Message(depositBlockhash)
					if err := json.Unmarshal(p[0], &msg); err != nil || !bytes.Equal(msg, want) {
						t.Error("wrong token amount or unexpected extra instruction")
					}
					fees++
					reply(5000)
				default:
					t.Error(method)
				}
			}, func(c *Config) {
				if assetID != SolanaDevnetUSDC {
					c.Networks[0].TestUSDTContract = mint
				}
				c.DepositQuotes = solanaQuoteSheet()
				c.DepositQuotes.Assets = append(c.DepositQuotes.Assets, DepositQuoteRate{assetID, "0.98", "0"})
			})
			q, err := s.QuoteWithdrawal(context.Background(), 1, assetID, devnetFeePayer, solOwner, decimal.NewFromInt(5))
			if err != nil || fees != 2 || q.CreateATA == existing || !q.FirstReceiptFeeAtoms.Equal(decimal.NewFromUint64(tc.funding)) || !q.NetAtoms.Equal(decimal.NewFromUint64(tc.net)) || q.GasRate.String() != "100" || q.Rate.String() != "0.98" {
				t.Fatal(q, fees, err)
			}
			// Internal moves transfer the requested amount intact and account for
			// gas and the actual ATA shortfall separately, even for a single atom.
			fee, funding, err := s.TreasuryMoveFees(context.Background(), assetID, devnetFeePayer, solOwner, "1")
			if err != nil || fee != 5000 || funding != int64(tc.funding) {
				t.Fatal("treasury costs", fee, funding, err)
			}
			if _, _, err = s.TreasuryMoveFees(context.Background(), assetID, devnetFeePayer, solOwner, "6000001"); err == nil {
				t.Fatal("insufficient tokens accepted")
			}
			if tc.funding == 2000000 {
				fees = 0
				_, err = s.QuoteWithdrawal(context.Background(), 1, assetID, devnetFeePayer, solOwner, decimal.New(2, -1))
				var ae *apperror.Error
				if !errors.As(err, &ae) || ae.Code != apperror.WithdrawalBudgetTooLow {
					t.Fatal("insufficient USD accepted", err)
				}
			}
		})
	}
}
