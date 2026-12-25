//go:build integration

package integration

import (
	"slices"
	"testing"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

func TestMerchantTONCreditReconciliation(t *testing.T) {
	for _, tc := range []struct {
		name, asset, total string
		combined           bool
	}{
		{"ton", chainassets.TONTestnetNative, "12.50", false},
		{"jetton", chainassets.TONDepositTestUSDT, "12.50", false},
		{"combined_ton", chainassets.TONTestnetNative, "12.50", true},
		{"combined_jetton", chainassets.TONDepositTestUSDT, "3.10", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := "credit_" + tc.name
			f := creditedTONFixture(t, name, tc.asset, false, tc.combined)
			admin := reviewAdmin(t, f.db, f.svc, testRun.Name("redis", name))
			read := func(scope string) bo.ChainUSDLine {
				t.Helper()
				r, err := f.svc.AdminChainUSD(f.ctx, admin, scope, 1)
				if err != nil || len(r.Items) != 1 || r.Payments != 1 || r.Deposits != 0 || r.Count != 1 {
					t.Fatal("TON merchant report", r, err)
				}
				return r.Items[0]
			}
			l := read(bo.ReconcileAll)
			if len(l.Issues) != 0 || l.OrderIdx != f.q.MerchantOrderIdx || l.ChainUSD != f.q.TargetUSD ||
				l.ExpectedUSD != tc.total || l.PostedUSD != l.ExpectedUSD || l.VoucherIdx == "" || l.VoucherIdx != l.LinkedVoucherIdx {
				t.Fatal("merchant amount or source", l)
			}
			raw := tc.total + "0000000000000001"
			mustExec(t, f.db, "UPDATE ton_deposit_order SET credited_usd=? WHERE quote_idx=?", raw, f.q.QuoteIdx)
			if fractional := read(bo.ReceiptIssues); fractional.RecordedUSD != raw || !slices.Contains(fractional.Issues, bo.CreditWrongAmount) {
				t.Fatal("lost fractional discrepancy", fractional)
			}
			// Losing the receipt must not hide an already credited order.
			mustExec(t, f.db, "DELETE FROM ton_deposit_order WHERE quote_idx=?", f.q.QuoteIdx)
			missing := read(bo.ReceiptIssues)
			if !slices.Contains(missing.Issues, bo.CreditReceiptMismatch) || missing.Transaction != "" || missing.OrderIdx != l.OrderIdx ||
				missing.VoucherIdx != l.VoucherIdx || missing.PostedUSD != l.PostedUSD {
				t.Fatal("missing receipt not traced back to order", missing)
			}
		})
	}
}
