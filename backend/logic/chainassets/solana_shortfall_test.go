package chainassets

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
)

// Use the recorded account and fee snapshots, with a simulated two-signer
// shortfall envelope. A shortfall must not introduce a storage deposit.
func TestTokenShortfallRPC(t *testing.T) {
	for _, tc := range []struct {
		token, id, rate string
		atoms           uint64
	}{
		{"usdc", SolanaDevnetUSDC, "1.02", 11000},
		{"usdt", SolanaDevnetTestUSDTPrefix + depositTestUSDTMint, "0.98", 11225},
	} {
		t.Run(tc.token, func(t *testing.T) {
			raw, err := os.ReadFile("testdata/solana-" + tc.token + "-deposit-existing.json")
			if err != nil {
				t.Fatal(err)
			}
			var f struct {
				Addresses                          struct{ User, Sponsor, Recipient string }
				Genesis, SourceATA, DestinationATA string
				Block, Status                      json.RawMessage
				Meta                               struct {
					Fee                                      uint64
					Err, PreTokenBalances, PostTokenBalances json.RawMessage
					PreBalances, PostBalances                []uint64
				}
				AccountSnapshot struct{ Value []json.RawMessage }
				Fees            []struct{ Response json.RawMessage }
				Receipt         struct{ Slot int64 }
			}
			if err = json.Unmarshal(raw, &f); err != nil {
				t.Fatal(err)
			}
			// The historic transfer had no memo. Model the extra read-only
			// memo program without changing the recorded account deltas.
			f.Meta.PreBalances = append(f.Meta.PreBalances, 1)
			f.Meta.PostBalances = append(f.Meta.PostBalances, 1)
			transfer := SolShortfallTransfer{AssetID: tc.id, Wallet: f.Addresses.User, Collector: f.Addresses.Recipient, Atoms: tc.atoms}
			for _, missing := range []int{-1, 0, 1} {
				accounts := append([]json.RawMessage(nil), f.AccountSnapshot.Value...)
				if missing >= 0 {
					accounts[missing] = nil
				}
				var wire []byte
				s := service(t, SolanaDevnet, func(w http.ResponseWriter, r *http.Request) {
					method, params := rpcInput(t, r)
					switch method {
					case "getGenesisHash":
						rpcResult(w, f.Genesis)
					case "getLatestBlockhash":
						rpcResult(w, f.Block)
					case "getBalance":
						if string(params[0]) != `"`+f.Addresses.Sponsor+`"` {
							t.Error("payer SOL was required")
						}
						rpcResult(w, map[string]int{"value": 10000})
					case "getMultipleAccounts":
						var keys []string
						if json.Unmarshal(params[0], &keys) != nil || len(keys) != 2 || keys[0] != f.SourceATA || keys[1] != f.DestinationATA {
							t.Error("wrong token accounts")
						}
						rpcResult(w, map[string]any{"value": accounts})
					case "getFeeForMessage":
						rpcResult(w, f.Fees[1].Response)
					case "getSignatureStatuses":
						rpcResult(w, map[string]any{"context": map[string]int64{"slot": f.Receipt.Slot + 1}, "value": []any{f.Status}})
					case "getTransaction":
						rpcResult(w, map[string]any{"slot": f.Receipt.Slot, "transaction": []string{base64.StdEncoding.EncodeToString(wire), "base64"}, "meta": f.Meta})
					default:
						t.Errorf("unexpected shortfall RPC %s", method)
					}
				}, func(c *Config) {
					c.DepositQuotes = solanaQuoteSheet()
					route := &SolanaDepositFeeConfig{f.Addresses.Sponsor, f.Addresses.Recipient}
					if tc.id == SolanaDevnetUSDC {
						c.DepositQuotes.SolanaUSDC = route
					} else {
						c.Networks[0].TestUSDTContract = depositTestUSDTMint
						c.DepositQuotes.SolanaTestUSDT = route
					}
					c.DepositQuotes.Assets = append(c.DepositQuotes.Assets, DepositQuoteRate{tc.id, tc.rate, "0"})
				})
				price, err := s.PriceSolShortfall(t.Context(), 7, transfer)
				if err != nil || price.Fee != 10000 || price.TokenUSD != tc.rate || price.SOLUSD != "100" {
					t.Fatal(price, err)
				}
				msg, err := transfer.Message(price.Sponsor, price.Blockhash, "dw-short:"+strings.Repeat("f", 64))
				if err != nil {
					t.Fatal(err)
				}
				err = s.CheckSolShortfall(t.Context(), msg, transfer, price.Sponsor, price.Fee)
				if (err == nil) != (missing < 0) {
					t.Fatal("preflight", missing, err)
				}
				if missing >= 0 {
					continue
				}
				wire = append(make([]byte, 129), msg...)
				wire[0] = 2
				obs, err := s.ObserveSolShortfall(t.Context(), wire, transfer, price.Fee)
				if err != nil || !obs.Finalized || obs.Failed || obs.Fee != price.Fee || obs.Funding != 0 {
					t.Fatal(obs, err)
				}
				wrong := transfer
				wrong.Atoms++
				if _, err = s.ObserveSolShortfall(t.Context(), wire, wrong, price.Fee); err == nil {
					t.Fatal("wrong token amount accepted")
				}
			}
		})
	}
}
