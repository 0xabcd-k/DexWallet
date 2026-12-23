package checkout

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

// Shared with the App signer. USDC token quantities must never be exposed in
// the legacy lamport fields, even when the reserve itself is paid in SOL.
func TestUSDCRefundStatement(t *testing.T) {
	data, err := os.ReadFile("testdata/usdc-surplus.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Quote   types.SolSurplusItem
		Message string
	}
	if err = json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	row := fixture.Quote
	v := bo.SurplusView{Asset: chainassets.SolanaDevnetUSDC, Wallet: row.Wallet, Collector: row.Collector, Incoming: bo.SurplusKey{Signature: row.Incoming},
		Responsibility: bo.SurplusPayer, State: bo.SurplusReady, Excess: "600000", Pending: "600000"}
	q := bo.SurplusQuote{SurplusView: v, Sponsor: row.Sponsor, Net: "275259", NetworkFee: 5000, TotalCap: 15463, FundingCap: 309278, ValidUntil: row.ValidUntil,
		SurplusPricing: bo.SurplusPricing{SOLUSD: "3000", USDCUSD: "0.97", Funding: 100000}}
	item := surplusItem(bo.AppSurplus{SurplusView: v, EventIdx: row.EventIdx, QuoteIdx: row.QuoteIdx, Quote: &q})
	if item != row || q.Message() != fixture.Message {
		t.Fatalf("USDC terms differ: %+v\n%s", item, q.Message())
	}
}
