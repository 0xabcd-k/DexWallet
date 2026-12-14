package chainreceipt

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

// Another transaction opens the authorized destination after prepare. The
// idempotent create becomes a no-op; charge only the fee observed in this tx.
func TestAuthorizedATAAlreadyCreatedHasZeroFunding(t *testing.T) {
	raw, err := os.ReadFile("testdata/spl-payout-usdc-new.json")
	if err != nil {
		t.Fatal(err)
	}
	var capture struct {
		Receipt  Receipt
		Evidence chainassets.SolanaEvidence
		Intent   struct{ Sender, Recipient, Mint, TokenAtoms, Blockhash string }
	}
	if err = json.Unmarshal(raw, &capture); err != nil {
		t.Fatal(err)
	}
	p := capture.Intent
	transfer, err := solanaspl.New(p.Sender, p.Recipient, p.Mint, p.TokenAtoms, true)
	if err != nil {
		t.Fatal(err)
	}
	var tx map[string]any
	decoder := json.NewDecoder(bytes.NewReader(capture.Evidence.Transaction))
	decoder.UseNumber()
	if err = decoder.Decode(&tx); err != nil {
		t.Fatal(err)
	}
	meta := tx["meta"].(map[string]any)
	before, after := meta["preBalances"].([]any), meta["postBalances"].([]any)
	const dest = 1 // idempotent-create layout
	before[dest] = after[dest]
	paid, err := after[0].(json.Number).Int64()
	if err != nil {
		t.Fatal(err)
	}
	fee, err := meta["fee"].(json.Number).Int64()
	if err != nil {
		t.Fatal(err)
	}
	before[0] = paid + fee
	for _, item := range meta["postTokenBalances"].([]any) {
		row := item.(map[string]any)
		idx, err := row["accountIndex"].(json.Number).Int64()
		if err != nil {
			t.Fatal(err)
		}
		if idx == dest {
			copy := map[string]any{}
			for k, v := range row {
				copy[k] = v
			}
			copy["uiTokenAmount"] = map[string]any{"amount": "0", "decimals": solanaspl.Decimals}
			meta["preTokenBalances"] = append(meta["preTokenBalances"].([]any), copy)
		}
	}
	modified, err := json.Marshal(tx)
	if err != nil {
		t.Fatal(err)
	}
	funding, err := verifySPLPayout(transfer, capture.Receipt, p.Blockhash, modified)
	if err != nil || funding != 0 {
		t.Fatal(funding, err)
	}
	// Even matching SOL movements cannot justify a second storage charge
	// when the receipt shows the original ATA was already initialized.
	destAfter, err := after[dest].(json.Number).Int64()
	if err != nil {
		t.Fatal(err)
	}
	before[dest] = destAfter - 1
	before[0] = paid + fee + 1
	modified, err = json.Marshal(tx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = verifySPLPayout(transfer, capture.Receipt, p.Blockhash, modified); err == nil {
		t.Fatal("charged storage twice for an existing ATA")
	}
}

// Replay the exact finalized A05 transfer with the original asset and fee payer.
func TestRecordedUSDCWithdrawal(t *testing.T) {
	checkRecordedWithdrawal(t, "usdc-withdrawal-devnet", chainassets.SolanaDevnetUSDC, "5fThzVe3dkPRh5BYMYAKJD55sA2jV7TkfR6y2Z3jA3qMRS8FFzPZBEnW2x7KVsmQWG4ZqWdwHAhT3UsC6A5meism", "4a1Wt2GxXTnibs3ZsD85RtyDj12sPExxoDVDzGnyTL9m", "4999500", 527610532)
}
func TestRecordedTestUSDTWithdrawal(t *testing.T) {
	const id = chainassets.SolanaDevnetTestUSDTPrefix + "2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5"
	checkRecordedWithdrawal(t, "test-usdt-withdrawal-devnet", id, "5sMSWe4t3fxGiHKSEP8yBfF46dQK8TP23eQ8PqPvYE4CPn7Jg2doFj4Xu2mBCsvufFHfSSYUxe2Gh5wLu8rAxY67", "Cr7LerGv3VGtyfseALfr2rih464NBC2w4dLhsaWZM5p8", "5101530", 527615772)
}
func checkRecordedWithdrawal(t *testing.T, file, id, signature, blockhash, atoms string, slot int64) {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + file + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var evidence chainassets.SolanaEvidence
	if err = json.Unmarshal(raw, &evidence); err != nil {
		t.Fatal(err)
	}
	const sender = "9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf"
	r := Request{AssetID: id, Network: chainassets.SolanaDevnet, Signature: signature, Recipient: "DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN", Atoms: atoms}
	mint, ok := chainassets.SolanaTokenMint(id)
	if !ok {
		t.Fatal("invalid test token", id)
	}
	asset := chainassets.Asset{ID: id, Contract: mint, Decimals: solanaspl.Decimals}
	proof, err := verify(r, asset, evidence)
	if err != nil || proof.Transaction.Slot != slot || proof.Transaction.FeeAtoms != "5000" {
		t.Fatal(proof.Transaction, err)
	}
	transfer, err := solanaspl.New(sender, r.Recipient, mint, atoms, false)
	if err != nil {
		t.Fatal(err)
	}
	funding, err := verifySPLPayout(transfer, proof, blockhash, evidence.Transaction)
	if err != nil || funding != 0 {
		t.Fatal(funding, err)
	}
}
