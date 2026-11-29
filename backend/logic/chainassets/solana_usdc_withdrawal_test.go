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

func TestUSDCWithdrawalPricesExistingATA(t *testing.T) {
	checkWithdrawalATA(t, SolanaDevnetUSDC, DevnetUSDCMint, apperror.WithdrawalUsdcAccountRequired)
}
func TestTestUSDTWithdrawalPricesExistingATA(t *testing.T) {
	checkWithdrawalATA(t, SolanaDevnetTestUSDTPrefix+depositTestUSDTMint, depositTestUSDTMint, apperror.WithdrawalTestUsdtAccountRequired)
}
func checkWithdrawalATA(t *testing.T, assetID, mint string, missingCode apperror.Code) {
	t.Helper()
	for _, existing := range []bool{true, false} {
		t.Run(map[bool]string{true: "existing", false: "missing"}[existing], func(t *testing.T) {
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
						}
						reply([]any{token(devnetFeePayer, "6000000"), dest})
					case devnetFeePayer:
						reply([]any{map[string]any{"owner": solanaspl.SystemProgram, "executable": false, "space": 0, "lamports": 10000000}, nil})
					default:
						t.Error("unknown account query")
					}
				case "getMinimumBalanceForRentExemption":
					if string(p[0]) != "0" {
						t.Error("attempted to fund a token account")
					}
					rpcResult(w, 890880)
				case "getFeeForMessage":
					var msg []byte
					exact := transfer
					if fees == 1 {
						exact.Amount = 5101530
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
			if !existing {
				var ae *apperror.Error
				if !errors.As(err, &ae) || ae.Code != missingCode || fees != 0 {
					t.Fatal("missing ATA", err, fees)
				}
				return
			}
			if err != nil || fees != 2 || q.NetAtoms.String() != "5101530" || q.GasRate.String() != "100" || q.Rate.String() != "0.98" {
				t.Fatal(q, fees, err)
			}
		})
	}
}
