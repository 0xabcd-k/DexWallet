package chainreceipt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

type tonWithdrawalSample struct {
	Request                            TONSentRequest
	SenderTx, RecipientTx, MessageHash string
	Evidence                           chainassets.TONEvidence
}

func tonWithdrawalSamples(t *testing.T) map[string]tonWithdrawalSample {
	t.Helper()
	var samples map[string]tonWithdrawalSample
	raw, err := os.ReadFile("testdata/ton-native-withdrawal-cost.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &samples); err != nil {
		t.Fatal(err)
	}
	return samples
}

func TestTONNativeWithdrawalCosts(t *testing.T) { checkTONWithdrawalSamples(t, nil) }

func checkTONWithdrawalSamples(t *testing.T, live tonSendSource) {
	t.Helper()
	samples := tonWithdrawalSamples(t)
	if samples["active"].Request.Recipient == samples["fresh"].Request.Recipient || samples["fresh"].Request.Recipient != samples["repeat"].Request.Recipient {
		t.Fatal("expected separate active wallet and two transfers to the same undeployed wallet")
	}
	for _, tc := range []struct {
		name, platformFee, platformStorage, recipientFee, recipientIncrease string
	}{
		{"active", "421875", "34140", "38907", "9961093"},
		{"fresh", "387736", "1", "0", "10000000"},
		{"repeat", "387747", "12", "1", "9999999"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := samples[tc.name]
			if s.Request.Atoms != "10000000" || s.Request.Sender != "0:946a8fab314a8d2b92104dc2f3a8253bc6ccbdf7a964148ab895d6faa6bf2212" {
				t.Fatal("unexpected test payout")
			}
			proof := s.Evidence
			if live != nil {
				// The RPC reader spaces requests within each trace. Also separate
				// adjacent traces when sharing the unauthenticated 1-RPS endpoint.
				if tc.name != "active" && os.Getenv("DEXWALLET_CHAIN_TON_TESTNET_API_KEY") == "" {
					time.Sleep(1500 * time.Millisecond)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
				defer cancel()
				var err error
				proof, err = live.ReadTONSendEvidence(ctx, chainassets.TONTestnet, s.Request.BodyHash)
				if err != nil {
					t.Fatal(err)
				}
			}
			receipt, got, err := verifyTONNativeWithdrawalCost(s.Request, proof)
			want := TONNativeWithdrawalCost{SenderTx: s.SenderTx, RecipientTx: s.RecipientTx, MessageHash: s.MessageHash, SentNano: s.Request.Atoms,
				PlatformFeeNano: tc.platformFee, StorageNano: tc.platformStorage, ChargeableNano: "387735",
				RecipientFeeNano: tc.recipientFee, RecipientGainNano: tc.recipientIncrease}
			if err != nil || got != want {
				t.Fatalf("cost %+v, want %+v: %v", got, want, err)
			}
			t.Logf("masterchain=%d, finalized cost %+v", receipt.Transaction.Slot, got)
		})
	}
}

func TestTONWithdrawalCostRequiresOriginalAndBalancedEvidence(t *testing.T) {
	samples := tonWithdrawalSamples(t)
	fresh := samples["fresh"]
	for _, tc := range []struct {
		name   string
		change func(*chainassets.TONEvidence)
	}{
		{"different signed payout to same address and amount", func(e *chainassets.TONEvidence) { *e = samples["repeat"].Evidence }},
		{"missing treasury storage fee", func(e *chainassets.TONEvidence) {
			editTON(&e.Parent, func(tx map[string]any) { delete(tx["description"].(map[string]any), "storage_ph") })
		}},
		{"storage greater than transaction fee", func(e *chainassets.TONEvidence) {
			editTON(&e.Parent, func(tx map[string]any) {
				tx["description"].(map[string]any)["storage_ph"].(map[string]any)["storage_fees_collected"] = "343291"
			})
		}},
		{"missing first receipt balance", func(e *chainassets.TONEvidence) {
			editTON(&e.Transaction, func(tx map[string]any) { delete(tx, "account_state_before") })
		}},
		{"incomplete active state", func(e *chainassets.TONEvidence) {
			editTON(&e.Parent, func(tx map[string]any) { tx["account_state_before"].(map[string]any)["balance"] = nil })
		}},
		{"unrelated treasury debit", func(e *chainassets.TONEvidence) {
			editTON(&e.Parent, func(tx map[string]any) { tx["account_state_after"].(map[string]any)["balance"] = "1" })
		}},
		{"inconsistent recipient net", func(e *chainassets.TONEvidence) {
			editTON(&e.Transaction, func(tx map[string]any) { tx["account_state_after"].(map[string]any)["balance"] = "9999999" })
		}},
		{"unconfirmed receiver", func(e *chainassets.TONEvidence) {
			editTON(&e.Transaction, func(tx map[string]any) { tx["finality"] = "pending" })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := fresh.Evidence
			tc.change(&e)
			_, cost, err := verifyTONNativeWithdrawalCost(fresh.Request, e)
			if err == nil || cost != (TONNativeWithdrawalCost{}) {
				t.Fatal("returned chargeable cost for unrelated or incomplete evidence", cost, err)
			}
			if tc.name == "unconfirmed receiver" && !errors.Is(err, ErrUnconfirmed) {
				t.Fatal(err)
			}
		})
	}
}

func TestTONMerchantTinyReturnNetAndOriginalHash(t *testing.T) {
	var sample tonWithdrawalSample
	raw, err := os.ReadFile("testdata/ton-merchant-return.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &sample); err != nil {
		t.Fatal(err)
	}
	costs, err := VerifyTONMerchantReturn(sample.Request, sample.Evidence)
	if err != nil || costs.RecipientGainNano != "27" || costs.SentNano != "37" || costs.RecipientFeeNano != "10" || costs.ChargeableNano != "511403" {
		t.Fatal(costs, err)
	}
	wrong := sample.Request
	wrong.BodyHash = costs.MessageHash
	if _, err = VerifyTONMerchantReturn(wrong, sample.Evidence); err == nil || errors.Is(err, ErrTONDispatchAbsent) {
		t.Fatal("different external body accepted or treated as absent", err)
	}
	empty := chainassets.TONEvidence{Parent: json.RawMessage(`{"transactions":[]}`)}
	if _, err = VerifyTONMerchantReturn(sample.Request, empty); !errors.Is(err, ErrTONDispatchAbsent) {
		t.Fatal("absent", err)
	}
	missing := sample.Evidence
	missing.Transaction = nil
	if _, err = VerifyTONMerchantReturn(sample.Request, missing); !errors.Is(err, ErrUnconfirmed) || errors.Is(err, ErrTONDispatchAbsent) {
		t.Fatal("observed sender must wait for delivery", err)
	}
}
