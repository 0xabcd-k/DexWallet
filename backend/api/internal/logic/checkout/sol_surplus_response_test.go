package checkout

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/ethereum/go-ethereum/accounts"
)

// Shared with the App signer. SPL token quantities must never be exposed in
// the legacy lamport fields, even when the reserve itself is paid in SOL.
func TestUSDCRefundStatement(t *testing.T) {
	testTokenRefundStatement(t, "usdc", chainassets.SolanaDevnetUSDC, "0.97", "275259", 15463, 309278)
}

func TestProjectUSDTRefundStatement(t *testing.T) {
	testTokenRefundStatement(t, "test-usdt", chainassets.SolanaDevnetTestUSDTPrefix+"2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5", "0.98", "278572", 15306, 306122)
}

func testTokenRefundStatement(t *testing.T, name, asset, rate, net string, gas, reserve int64) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name + "-surplus.json")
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
	v := bo.SurplusView{Asset: asset, Wallet: row.Wallet, Collector: row.Collector, Incoming: bo.SurplusKey{Signature: row.Incoming},
		Responsibility: bo.SurplusPayer, State: bo.SurplusReady, Excess: "600000", Pending: "600000"}
	q := bo.SurplusQuote{SurplusView: v, Sponsor: row.Sponsor, Net: net, NetworkFee: 5000, TotalCap: gas, FundingCap: reserve, ValidUntil: row.ValidUntil,
		SurplusPricing: bo.SurplusPricing{SOLUSD: "3000", TokenUSD: rate, Funding: 100000}}
	item := surplusItem(bo.AppSurplus{SurplusView: v, EventIdx: row.EventIdx, QuoteIdx: row.QuoteIdx, Quote: &q})
	if item != row || q.Message() != fixture.Message {
		t.Fatalf("token terms differ: %+v\n%s", item, q.Message())
	}
	for _, kind := range []string{chainreceipt.RefundDuplicate, chainreceipt.RefundLate, chainreceipt.RefundUnderpaid} {
		q.ReturnKind, row.ReturnKind, row.ExecutionEnabled = kind, kind, true
		want := strings.NewReplacer("surplus refund", kind+" refund", "Original excess", "Original receipt").Replace(fixture.Message)
		item = surplusItem(bo.AppSurplus{SurplusView: q.SurplusView, EventIdx: row.EventIdx, QuoteIdx: row.QuoteIdx, Quote: &q, ExecutionEnabled: true})
		if item != row || q.Message() != want {
			t.Fatalf("whole receipt terms differ: %+v\n%s", item, q.Message())
		}
	}
}

func TestBaseSurplusStatement(t *testing.T) {
	for _, asset := range []string{"eth", "usdc"} {
		t.Run(asset, func(t *testing.T) {
			data, err := os.ReadFile("testdata/base-" + asset + "-surplus.json")
			if err != nil {
				t.Fatal(err)
			}
			var fixture struct {
				Quote           types.BaseSurplusItem
				Message, Digest string
			}
			if err = json.Unmarshal(data, &fixture); err != nil {
				t.Fatal(err)
			}
			r := fixture.Quote
			v := bo.BaseSurplus{Asset: r.AssetId, Contract: r.Contract, LogIndex: r.LogIndex, ETHUSD: r.EthUsd, USDCUSD: r.UsdcUsd, BudgetAtoms: r.BudgetAtoms, EventIdx: r.EventIdx, Incoming: r.Incoming, Collector: r.Collector, Wallet: r.Wallet, State: bo.SurplusReady, Responsibility: bo.SurplusPayer,
				ExcessAtoms: r.ExcessAtoms, PendingAtoms: r.PendingAtoms, ChargedAtoms: r.ChargedAtoms, Outgoing: r.Outgoing, LastFeeWei: r.LastFeeWei, QuoteIdx: r.QuoteIdx,
				Sponsor: r.Sponsor, BudgetWei: r.BudgetWei, TotalCapAtoms: r.TotalCapAtoms, NetAtoms: r.NetAtoms, ValidUntil: r.ValidUntil}
			if baseSurplusItem(v) != r || v.Message() != fixture.Message || hex.EncodeToString(accounts.TextHash([]byte(v.Message()))) != fixture.Digest {
				t.Fatal("Base statement differs from App", v.Message())
			}
			for _, kind := range []string{chainreceipt.RefundDuplicate, chainreceipt.RefundLate, chainreceipt.RefundUnderpaid} {
				v.ReturnKind, r.ReturnKind = kind, kind
				v.ExecutionEnabled, r.ExecutionEnabled = true, true
				want := strings.NewReplacer("surplus refund", kind+" refund", "Original excess", "Original receipt").Replace(fixture.Message)
				if baseSurplusItem(v) != r || v.Message() != want {
					t.Fatalf("%s refund statement differs from App: %s", kind, v.Message())
				}
			}
		})
	}
}
