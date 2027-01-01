//go:build integration

package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/auth"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Backoffice pages use history routes. Each app gets its own origin and the
// same isolated API. Both staff sessions come from the backoffice login test.
func backofficeSite(t *testing.T, api http.Handler, app string) string {
	t.Helper()
	root := "../../../../frontend/apps/" + app + "/dist"
	mux := http.NewServeMux()
	mux.Handle("/api/", http.StripPrefix("/api", api))
	mux.Handle("/assets/", http.FileServer(http.Dir(root)))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, root+"/index.html")
	})
	site := httptest.NewServer(mux)
	t.Cleanup(site.Close)
	return site.URL
}

func checkMerchantBalanceBrowser(t *testing.T, s *shared.ServiceContext, api http.Handler, admin, merchant string, proofs *auth.Proofs) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	const telegramID = 52001
	const fundingID = 700003 // Distinct from the two payment fixtures in checkMerchantBalance.
	const orderNo = "mini-balance-52001"
	payer, err := s.Users.ResolveOrCreateVerifiedTelegram(ctx, user.VerifiedTelegram{TelegramUserID: telegramID, FirstName: "Test User"})
	if err != nil {
		t.Fatal(err)
	}
	id := payer.User.Id
	if err = testRun.Record("redis", s.RedisKey("user", strconv.FormatInt(id, 10))); err != nil {
		t.Fatal(err)
	}
	// Fund only the new payer through the ledger. No order or refund is seeded.
	if err := s.Tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		amount := decimal.NewFromInt(20)
		_, err := s.Accounts.Post(ctx, tx, account.Posting{
			Source: account.Source{Type: account.BusinessDeposit, ID: fundingID, Action: account.ActionPost},
			Entries: []account.Entry{
				account.Credit(id, accounts.KindUSD, amount),
				{System: account.SystemUSDClearing, Side: account.SideDebit, Amount: amount}},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	runUserBrowser(t, ctx, api, "merchant-balance.mjs", map[string]string{
		"merchantOrigin": backofficeSite(t, api, "merchant"), "merchant": merchant,
		"adminOrigin": backofficeSite(t, api, "admin"), "admin": admin,
		"launch": signedMiniAppLaunch(t, proofs, telegramID, 1), "orderNo": orderNo,
	})
	checkMerchantBrowserLedger(t, s, id, orderNo)
}

func checkMerchantBrowserLedger(t *testing.T, s *shared.ServiceContext, payer int64, orderNo string) {
	t.Helper()
	var payment, refund int64
	err := s.DB.QueryRowContext(t.Context(), `SELECT p.voucher_id,r.voucher_id
		FROM merchant_order o JOIN merchant_balance_payment p ON p.id=o.id
		JOIN merchant_balance_refund r ON r.order_id=o.id
		JOIN ledger_voucher pv ON pv.id=p.voucher_id AND pv.business_id=o.id AND pv.business_type=?
		JOIN ledger_voucher rv ON rv.id=r.voucher_id AND rv.business_id=r.id AND rv.business_type=?
		WHERE o.order_no=? AND o.state='paid' AND p.payer_id=? AND r.state='refunded'
		  AND o.amount_usd=12.50 AND p.amount_usd=o.amount_usd AND r.amount_usd=o.amount_usd
		  AND rv.original_voucher_id=pv.id AND (SELECT COUNT(*) FROM merchant_balance_refund WHERE order_id=o.id)=1`,
		account.BusinessPayment, account.BusinessMerchantRefund, orderNo, payer).Scan(&payment, &refund)
	if err != nil {
		t.Fatal("expected one full refund linked to the paid order", err)
	}
	check := func(voucher int64, userSide, merchantSide account.Side, after string) {
		t.Helper()
		var lines, personal, payable int
		err := s.DB.QueryRowContext(t.Context(), `SELECT COUNT(*),
			COUNT(CASE WHEN a.user_id=? AND a.kind=? AND e.balance_part=? AND e.side=? AND e.balance_after=? AND e.unit=? AND e.amount=12.50 THEN 1 END),
			COUNT(CASE WHEN e.system_code=? AND e.side=? AND e.unit=? AND e.amount=12.50 THEN 1 END)
			FROM ledger_entry e LEFT JOIN user_account a ON a.id=e.account_id WHERE e.voucher_id=?`,
			payer, accounts.KindUSD, accounts.BalanceAvailable, userSide, after, accounts.UnitUSD,
			account.SystemMerchantPayable, merchantSide, accounts.UnitUSD, voucher).Scan(&lines, &personal, &payable)
		if err != nil || lines != 2 || personal != 1 || payable != 1 {
			t.Fatalf("voucher %d: lines=%d payer=%d merchant=%d err=%v", voucher, lines, personal, payable, err)
		}
	}
	check(payment, account.SideDebit, account.SideCredit, "7.50")
	check(refund, account.SideCredit, account.SideDebit, "20.00")
	t.Log("One payment and one linked refund, each with two balanced USD entries. Payer $20.00 → $7.50 → $20.00.")
}
