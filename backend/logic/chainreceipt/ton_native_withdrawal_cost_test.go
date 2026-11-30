package chainreceipt

import (
	"context"
	"encoding/json"
	"math/big"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

// Read historical balances at each transaction. A wallet-wide balance snapshot
// can include other transfers between the two observations.
type tonCostAccountState struct {
	Status  string          `json:"account_status"`
	Balance json.RawMessage `json:"balance"`
}

func (s tonCostAccountState) amount(t *testing.T, status string) *big.Int {
	t.Helper()
	// TON Center represents a never-created account's balance as null.
	if status == "nonexist" && s.Status == "" && string(s.Balance) == "null" {
		return new(big.Int)
	}
	var raw string
	if s.Status != status || json.Unmarshal(s.Balance, &raw) != nil {
		t.Fatalf("incorrect %s account balance: %s", status, s.Balance)
	}
	return sampleNano(t, raw)
}

func sampleNano(t *testing.T, raw string) *big.Int {
	t.Helper()
	n, err := tonNumber(raw, 120, false)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

type tonCostTransaction struct {
	Before         tonCostAccountState `json:"account_state_before"`
	After          tonCostAccountState `json:"account_state_after"`
	OriginalStatus string              `json:"orig_status"`
	EndStatus      string              `json:"end_status"`
	TotalFees      string              `json:"total_fees"`
	Description    struct {
		Storage struct {
			Collected string `json:"storage_fees_collected"`
		} `json:"storage_ph"`
		Compute struct{ Reason string } `json:"compute_ph"`
	} `json:"description"`
	Out []struct {
		ForwardFee string `json:"fwd_fee"`
	} `json:"out_msgs"`
}

func costTransaction(t *testing.T, raw json.RawMessage, before, after string) (tonCostTransaction, *big.Int) {
	t.Helper()
	var page struct{ Transactions []tonCostTransaction }
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Transactions) != 1 {
		t.Fatalf("expected one transaction: %v", err)
	}
	tx := page.Transactions[0]
	if tx.OriginalStatus != before || tx.EndStatus != after {
		t.Fatalf("unexpected account transition %s -> %s", tx.OriginalStatus, tx.EndStatus)
	}
	change := new(big.Int).Sub(tx.After.amount(t, after), tx.Before.amount(t, before))
	return tx, change
}

func TestTONNativeWithdrawalCosts(t *testing.T) { checkTONWithdrawalSamples(t, nil) }

func checkTONWithdrawalSamples(t *testing.T, live tonSendSource) {
	t.Helper()
	var samples map[string]struct {
		Request                            TONSentRequest
		SenderTx, RecipientTx, MessageHash string
		Evidence                           chainassets.TONEvidence
	}
	raw, err := os.ReadFile("testdata/ton-native-withdrawal-cost.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &samples); err != nil {
		t.Fatal(err)
	}
	if samples["active"].Request.Recipient == samples["fresh"].Request.Recipient || samples["fresh"].Request.Recipient != samples["repeat"].Request.Recipient {
		t.Fatal("expected separate active wallet and two transfers to the same undeployed wallet")
	}
	for _, tc := range []struct {
		name, before, after, computeReason                            string
		platformFee, platformStorage, recipientFee, recipientIncrease int64
	}{
		{"active", "active", "active", "", 421875, 34140, 38907, 9961093},
		{"fresh", "nonexist", "uninit", "no_state", 387736, 1, 0, 10000000},
		{"repeat", "uninit", "uninit", "no_state", 387747, 12, 1, 9999999},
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
			receipt, senderTx, messageHash, err := verifyTONSent(s.Request, proof)
			if err != nil || senderTx != s.SenderTx || messageHash != s.MessageHash || receipt.Transaction.Signature != s.RecipientTx || receipt.Event.Atoms != s.Request.Atoms {
				t.Fatalf("original transfer not proven: %v", err)
			}
			payer, payerDelta := costTransaction(t, proof.Parent, "active", "active")
			receiver, receiverDelta := costTransaction(t, proof.Transaction, tc.before, tc.after)
			amount := sampleNano(t, receipt.Event.Atoms)
			platformFee := new(big.Int).Sub(new(big.Int).Neg(payerDelta), amount)
			// Sender total_fees includes the action fee. Add only the remaining
			// forwarding fee carried by the one verified internal message.
			payerFees := new(big.Int).Add(sampleNano(t, payer.TotalFees), sampleNano(t, payer.Out[0].ForwardFee))
			recipientFee := sampleNano(t, receipt.Transaction.FeeAtoms)
			if platformFee.Cmp(payerFees) != 0 || new(big.Int).Add(receiverDelta, recipientFee).Cmp(amount) != 0 {
				t.Fatal("transaction fees and per-wallet balances do not reconcile")
			}
			storage := sampleNano(t, payer.Description.Storage.Collected)
			if platformFee.Cmp(big.NewInt(tc.platformFee)) != 0 || storage.Cmp(big.NewInt(tc.platformStorage)) != 0 || recipientFee.Cmp(big.NewInt(tc.recipientFee)) != 0 || receiverDelta.Cmp(big.NewInt(tc.recipientIncrease)) != 0 || receiver.Description.Compute.Reason != tc.computeReason {
				t.Fatal("withdrawal cost differs from finalized sample")
			}
			t.Logf("masterchain=%d messageNano=%s platformFeeNano=%s platformStorageNano=%s recipientFeeNano=%s recipientGainNano=%s", receipt.Transaction.Slot, amount, platformFee, storage, recipientFee, receiverDelta)
		})
	}
}
