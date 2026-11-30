package chainreceipt

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"strconv"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/xssnick/tonutils-go/tlb"
)

type interleavedWalletSample struct {
	Request                                    TONJettonSentRequest
	Debit, Refund, Dispatch, IndependentCredit json.RawMessage
	History                                    chainassets.TONJettonWalletHistory
}

func loadInterleavedWallet(t *testing.T) interleavedWalletSample {
	t.Helper()
	raw, err := os.ReadFile("testdata/ton-jetton-interleaved-wallet.json")
	if err != nil {
		t.Fatal(err)
	}
	var f interleavedWalletSample
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}
func walletSampleStep(t *testing.T, raw json.RawMessage) jettonWithdrawalStep {
	t.Helper()
	var step jettonWithdrawalStep
	if err := json.Unmarshal(raw, &step.tx); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &step.cost); err != nil {
		t.Fatal(err)
	}
	if err := normalizeTONTransaction(chainassets.TONTestnet, &step.tx, false); err != nil {
		t.Fatal(err)
	}
	return step
}

func TestJettonRefundInterleavedWallet(t *testing.T) {
	f := loadInterleavedWallet(t)
	sent, refund := walletSampleStep(t, f.Debit), walletSampleStep(t, f.Refund)
	_, err := verifyJettonRefundBalance(f.Request, sent, refund, nil)
	var gap *jettonRefundHistoryNeeded
	if !errors.As(err, &gap) || gap.start != 113143026000004 || gap.end != 113143026000011 || gap.mcBefore != 101345446 {
		t.Fatal("wrong historical lookup", err)
	}
	total, err := verifyJettonRefundBalance(f.Request, sent, refund, &f.History)
	if err != nil || total.String() != "48308790" {
		t.Fatal(total, err)
	}

	// The batch root cannot authorize an individual USD order.
	_, _, err = verifyJettonDispatch(f.Request, chainassets.TONEvidence{Dispatch: f.Dispatch})
	if !errors.Is(err, ErrConflict) {
		t.Fatal("multi-output treasury accepted", err)
	}

	for _, change := range []string{"missing transaction", "duplicate transaction", "different predecessor", "different account", "pending", "wrong opening data", "wrong closing tokens", "wrong closing TON", "wrong order amount", "wrong code"} {
		t.Run(change, func(t *testing.T) {
			h, r, last := f.History, f.Request, refund
			switch change {
			case "missing transaction":
				h.Transactions = nil
			case "duplicate transaction":
				h.Transactions = append(append([]json.RawMessage(nil), h.Transactions...), h.Transactions[0])
			case "different predecessor":
				last.cost.PreviousHash = sent.tx.Hash
			case "wrong opening data":
				h.InitialData = ""
			case "wrong closing tokens":
				last.cost.After.DataHash = sent.cost.Before.DataHash
			case "wrong closing TON":
				last.cost.After.Balance = json.RawMessage(`"145900509"`)
			case "wrong order amount":
				r.Atoms = "17001"
			case "wrong code":
				last.cost.After.CodeHash = sent.tx.Hash
			default:
				var tx map[string]any
				if err := json.Unmarshal(h.Transactions[0], &tx); err != nil {
					t.Fatal(err)
				}
				if change == "different account" {
					tx["account"] = r.Recipient
				} else {
					tx["finality"] = "pending"
				}
				h.Transactions = []json.RawMessage{marshalHistoryTest(t, tx)}
			}
			if got, err := verifyJettonRefundBalance(r, sent, last, &h); err == nil || got != nil {
				t.Fatal("accepted inconsistent history", got, err)
			}
		})
	}
}

func marshalHistoryTest(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Insert a separate, real 3,000-atom credit into the archived single withdrawal
// in memory. Only this test assigns it a different ordering; its original testnet
// transaction and the real interleaved batch are retained as separate evidence.
func TestSingleJettonWithdrawalWithInterleavedCredit(t *testing.T) {
	f := loadInterleavedWallet(t)
	var single struct {
		Request    TONJettonSentRequest
		Evidence   chainassets.TONEvidence
		WalletData map[string]map[string]string
	}
	raw, err := os.ReadFile("testdata/ton-jetton-recipient-bounce.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &single); err != nil {
		t.Fatal(err)
	}
	var page struct{ Traces []map[string]json.RawMessage }
	if err = json.Unmarshal(single.Evidence.Trace, &page); err != nil {
		t.Fatal(err)
	}
	var rows map[string]json.RawMessage
	if err = json.Unmarshal(page.Traces[0]["transactions"], &rows); err != nil {
		t.Fatal(err)
	}
	var sent, refund map[string]any
	var refundID string
	for id, raw := range rows {
		var x map[string]any
		if err = json.Unmarshal(raw, &x); err != nil {
			t.Fatal(err)
		}
		switch x["in_msg"].(map[string]any)["opcode"] {
		case "0x0f8a7ea5":
			sent = x
		case "0xffffffff":
			refund = x
			refundID = id
		}
	}
	var credit map[string]any
	if err = json.Unmarshal(f.IndependentCredit, &credit); err != nil {
		t.Fatal(err)
	}
	// This credit cost its wallet one nanoton of storage, charged to its own transaction.
	observed := walletSampleStep(t, f.IndependentCredit)
	if observed.delta().Cmp(big.NewInt(-1)) != 0 {
		t.Fatal(observed.delta())
	}
	lt, err := strconv.ParseUint(sent["lt"].(string), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	credit["mc_block_seqno"], credit["block_ref"], credit["now"] = sent["mc_block_seqno"], sent["block_ref"], sent["now"]
	credit["prev_trans_lt"], credit["prev_trans_hash"], credit["lt"] = sent["lt"], sent["hash"], strconv.FormatUint(lt+2, 10)
	credit["in_msg"].(map[string]any)["created_lt"] = strconv.FormatUint(lt+1, 10)
	credit["account_state_before"] = sent["account_state_after"]
	credit["account_state_after"] = map[string]any{"hash": observed.cost.After.Hash}
	refund["account_state_before"] = credit["account_state_after"]
	refund["prev_trans_lt"], refund["prev_trans_hash"] = credit["lt"], credit["hash"]
	end := refund["account_state_after"].(map[string]any)
	bal, ok := new(big.Int).SetString(end["balance"].(string), 10)
	if !ok {
		t.Fatal("invalid TON endpoint")
	}
	end["balance"] = bal.Add(bal, observed.delta()).String()
	// Original 100,000 tokens plus the 3,000 independent credit; the withdrawal is fully returned.
	initial := single.WalletData["before"]["sender"]
	boc, err := tonCell(initial)
	if err != nil {
		t.Fatal(err)
	}
	var data chainassets.TONStablecoinWalletData
	if err = tonPayload(boc, &data); err != nil {
		t.Fatal(err)
	}
	data.Tokens = tlb.MustFromNano(big.NewInt(103000), 6)
	snapshot, err := tlb.ToCell(data)
	if err != nil {
		t.Fatal(err)
	}
	end["data_hash"] = hex.EncodeToString(snapshot.Hash())
	e := single.Evidence
	rows[refundID] = marshalHistoryTest(t, refund)
	page.Traces[0]["transactions"] = marshalHistoryTest(t, rows)
	e.Trace = marshalHistoryTest(t, page)
	asset := chainassets.Asset{ID: single.Request.AssetID, Contract: single.Request.Master}
	_, _, _, err = verifyJettonWithdrawalEvidence(single.Request, asset, e)
	var gap *jettonRefundHistoryNeeded
	if !errors.As(err, &gap) {
		t.Fatal("missing history should leave the order pending", err)
	}
	e.JettonHistory = &chainassets.TONJettonWalletHistory{InitialData: initial, Transactions: []json.RawMessage{marshalHistoryTest(t, credit)}}
	_, _, _, err = verifyJettonWithdrawalEvidence(single.Request, asset, e)
	var failure *TONWithdrawalFailure
	if !errors.As(err, &failure) || failure.Facts().FeeNano != "2181341" || failure.Facts().StorageNano != "53" || failure.Facts().PlatformShortfall {
		t.Fatal("wrong order fee or liability", err)
	}
	var archived chainassets.TONEvidence
	if err = json.Unmarshal([]byte(failure.EvidenceJSON()), &archived); err != nil {
		t.Fatal(err)
	}
	_, _, _, err = verifyJettonWithdrawalEvidence(single.Request, asset, archived)
	var replay *TONWithdrawalFailure
	if !errors.As(err, &replay) || replay.Facts() != failure.Facts() {
		t.Fatal("archived replay differs", err)
	}
	credit["trace_id"] = sent["trace_id"]
	e.JettonHistory.Transactions[0] = marshalHistoryTest(t, credit)
	_, _, _, err = verifyJettonWithdrawalEvidence(single.Request, asset, e)
	if !errors.Is(err, ErrConflict) || errors.As(err, &replay) {
		t.Fatal("accepted extra transaction in the original trace", err)
	}
}
