package checkout

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
)

func TestTONSurplusStatement(t *testing.T) {
	data, err := os.ReadFile("testdata/ton-surplus.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Quote   types.TonSurplusItem
		Message string
	}
	if err = json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	q := fixture.Quote
	v := bo.TONSurplus{Asset: q.AssetId, EventIdx: q.EventIdx, Incoming: q.Incoming, Collector: q.Collector, Wallet: q.Wallet, State: bo.SurplusReady, Responsibility: bo.SurplusPayer,
		Excess: q.ExcessNano, Pending: q.PendingNano, Charged: 100000, Outgoing: q.Outgoing, QuoteIdx: q.QuoteIdx, PublicKey: q.PublicKey,
		Sponsor: q.Sponsor, Budget: 900000, TotalCap: 1000000, Send: 4000000, EstimatedGain: 3963572, ValidUntil: q.ValidUntil}
	if tonSurplusItem(v) != q || v.Message() != fixture.Message {
		t.Fatal("TON statement differs from App", v.Message())
	}
}

func TestTONUSDTSurplusStatement(t *testing.T) {
	data, err := os.ReadFile("testdata/ton-usdt-surplus.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Quote   types.TonSurplusItem
		Message string
	}
	if err = json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	q := fixture.Quote
	v := bo.TONSurplus{ExecutionEnabled: true, Asset: q.AssetId, EventIdx: q.EventIdx, Incoming: q.Incoming, Collector: q.Collector, Wallet: q.Wallet, State: bo.SurplusReady, Responsibility: bo.SurplusPayer,
		Excess: "50000", Pending: "47525", Charged: 2475, Outgoing: q.Outgoing, QuoteIdx: q.QuoteIdx, PublicKey: q.PublicKey, Sponsor: q.Sponsor,
		Budget: 9000000, TotalCap: 24752, Send: 25248, EstimatedGain: 25248, EstimatedFee: 2771941, EstimatedFunding: 14129, TONUSD: "2.5", USDTUSD: "1.01", ValidUntil: q.ValidUntil}
	if tonSurplusItem(v) != q || v.Message() != fixture.Message {
		t.Fatal("TON USDT statement differs from App", v.Message())
	}
}
