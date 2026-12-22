//go:build integration

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
)

type orderHTTPCall = func(string, string, string, any, int, string) (http.Header, json.RawMessage)

func orderFixture(no string) types.CreateMerchantOrderRequest {
	return types.CreateMerchantOrderRequest{OrderNo: no, Title: "Books", AmountUsd: "12.50", Note: "internal reference", Methods: []string{bo.OrderBalance, bo.OrderChain}, ValidMinutes: 15}
}
func readDashboard(t *testing.T, call orderHTTPCall, token string) types.MerchantDashboardData {
	t.Helper()
	_, raw := call("GET", "/v1/merchant/dashboard", token, nil, 200, "OK")
	var v types.MerchantDashboardData
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func checkMerchantOrders(t *testing.T, s *shared.ServiceContext, merchant, other string, sign func(string, string, any) string, call orderHTTPCall) {
	t.Helper()
	const manage = "/v1/merchant/orders"
	const api = "/v1/merchant-api/orders"
	ctx := context.Background()
	input := orderFixture("shop-001")
	if v := readDashboard(t, call, merchant); v.State != bo.Active || v.MerchantIdx == "" || v.DisplayName == "" || v.AvailableUsd != "0.00" || v.AsOf <= 0 || v.OrderCount != 0 {
		t.Fatal("empty dashboard", v)
	}
	call("GET", manage+"?view=unknown", merchant, nil, 400, "INVALID_ARGUMENT")
	load := func(method, path, token string, body any) types.MerchantOrderData {
		t.Helper()
		_, raw := call(method, path, token, body, 200, "OK")
		var v types.MerchantOrderData
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	var vouchers int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM ledger_voucher").Scan(&vouchers); err != nil {
		t.Fatal(err)
	}
	first := load("POST", api, sign("POST", api, input), input)
	if first.AmountUsd != "12.50" || first.State != bo.OrderOpen || first.ExpiresAt-first.CreatedAt != 15*60000 || !strings.HasPrefix(first.PayUrl, s.Config.Transfer.WebURL+"#/checkout/") || first.TelegramUrl == "" || first.MerchantName == "" {
		t.Fatal("new order", first)
	}
	equivalent := input
	equivalent.AmountUsd = "12.5"
	equivalent.Methods = []string{bo.OrderChain, bo.OrderBalance}
	replay := load("POST", manage, merchant, equivalent)
	if replay.Idx != first.Idx || replay.PayUrl != first.PayUrl || replay.ExpiresAt != first.ExpiresAt {
		t.Fatal("cross-entry replay", replay)
	}
	plain := map[string]any{"orderNo": input.OrderNo, "title": input.Title, "amountUsd": input.AmountUsd, "note": input.Note, "methods": input.Methods}
	if load("POST", manage, merchant, plain).Idx != first.Idx {
		t.Fatal("default window changed replay")
	}
	for _, change := range []func(*types.CreateMerchantOrderRequest){
		func(r *types.CreateMerchantOrderRequest) { r.AmountUsd = "12.51" }, func(r *types.CreateMerchantOrderRequest) { r.Note = "different" }, func(r *types.CreateMerchantOrderRequest) { r.Title = "different" }, func(r *types.CreateMerchantOrderRequest) { r.ValidMinutes = 30 }, func(r *types.CreateMerchantOrderRequest) { r.Methods = []string{bo.OrderBalance} },
	} {
		v := input
		change(&v)
		call("POST", manage, merchant, v, 409, "CONFLICT")
	}
	for _, change := range []func(*types.CreateMerchantOrderRequest){
		func(r *types.CreateMerchantOrderRequest) { r.AmountUsd = "0" }, func(r *types.CreateMerchantOrderRequest) { r.AmountUsd = "0.009" }, func(r *types.CreateMerchantOrderRequest) { r.ValidMinutes = 1441 }, func(r *types.CreateMerchantOrderRequest) { r.Methods = []string{"other"} }, func(r *types.CreateMerchantOrderRequest) { r.Methods = []string{bo.OrderBalance, bo.OrderBalance} },
	} {
		v := orderFixture("invalid")
		change(&v)
		call("POST", manage, merchant, v, 400, "INVALID_ARGUMENT")
	}
	otherPath := manage + "/" + input.OrderNo
	call("GET", otherPath, other, nil, 404, "NOT_FOUND")
	call("POST", otherPath+"/close", other, nil, 404, "NOT_FOUND")
	foreign := load("POST", manage, other, input)
	if foreign.Idx == first.Idx || foreign.PayUrl == first.PayUrl {
		t.Fatal("merchant order collision")
	}
	readPath := api + "/" + input.OrderNo
	if read := load("GET", readPath, sign("GET", readPath, nil), nil); read.Idx != first.Idx {
		t.Fatal("API recovery", read)
	}
	_, raw := call("GET", manage, other, nil, 200, "OK")
	var list types.MerchantOrderListData
	if json.Unmarshal(raw, &list) != nil || len(list.Items) != 1 || list.Items[0].Idx != foreign.Idx {
		t.Fatal("unscoped list", list)
	}
	const export = "/v1/merchant/order-export"
	day := time.UnixMilli(first.CreatedAt).UTC().Format(time.DateOnly)
	query := "?orderIdx=" + first.Idx + "&orderNo=shop-001&paymentState=open&deliveryState=none&refundState=none&minUsd=12.5&maxUsd=12.50&createdFrom=" + day + "&createdTo=" + day
	_, raw = call("GET", manage+query, merchant, nil, 200, "OK")
	if json.Unmarshal(raw, &list) != nil || len(list.Items) != 1 || list.Items[0].Idx != first.Idx {
		t.Fatal("filtered list", list)
	}
	_, raw = call("GET", export+query, merchant, nil, 200, "OK")
	var file types.MerchantOrderExportData
	if json.Unmarshal(raw, &file) != nil || file.State != bo.OrderExportReady || len(file.Items) != 1 || file.Items[0].Idx != first.Idx || strings.Contains(string(raw), "payUrl") || strings.Contains(string(raw), input.Note) {
		t.Fatal("export scope", file)
	}
	_, raw = call("GET", export+query, other, nil, 200, "OK")
	if json.Unmarshal(raw, &file) != nil || len(file.Items) != 0 {
		t.Fatal("foreign export", file)
	}
	for _, bad := range []string{"createdFrom=2026-02-30", "createdFrom=2026-12-01&createdTo=2026-11-30", "minUsd=0.001", "minUsd=10&maxUsd=9.99", "orderIdx=bad", "orderNo=abc!", "paymentState=unknown", "refundState=quoted", "deliveryState=invalid"} {
		call("GET", export+"?"+bad, merchant, nil, 400, "INVALID_ARGUMENT")
	}
	temp := orderFixture("close-test")
	v := load("POST", manage, merchant, temp)
	closePath := api + "/" + temp.OrderNo + "/close"
	closed := load("POST", closePath, sign("POST", closePath, nil), nil)
	if closed.Idx != v.Idx || closed.State != bo.OrderClosed || load("POST", manage+"/"+temp.OrderNo+"/close", merchant, nil).State != bo.OrderClosed || load("POST", manage, merchant, temp).State != bo.OrderClosed {
		t.Fatal("closed reopened", closed)
	}
	for _, no := range []string{temp.OrderNo, "shop-001"} {
		item := load("GET", manage+"/"+no, merchant, nil)
		if len(item.Timeline) == 0 || item.Timeline[0].Kind != bo.OrderCreatedEvent || item.Timeline[0].At != item.CreatedAt {
			t.Fatal("creation history", item)
		}
		if no == temp.OrderNo && (len(item.Timeline) != 2 || item.Timeline[1].Kind != bo.OrderClosedEvent) {
			t.Fatal("manual closure history", item)
		}
	}
	expiredInput := orderFixture("expiry-test")
	exp := load("POST", manage, merchant, expiredInput)
	if _, err := s.DB.Exec("UPDATE merchant_order SET created_at=TIMESTAMPADD(MINUTE,-15,UTC_TIMESTAMP(3)),expires_at=UTC_TIMESTAMP(3) WHERE order_no=?", expiredInput.OrderNo); err != nil {
		t.Fatal(err)
	}
	if expired := load("POST", manage+"/"+expiredInput.OrderNo+"/close", merchant, nil); expired.State != bo.OrderExpired || expired.Idx != exp.Idx || load("POST", manage, merchant, expiredInput).State != bo.OrderExpired {
		t.Fatal("expiry", expired)
	}
	if item := load("GET", manage+"/"+expiredInput.OrderNo, merchant, nil); len(item.Timeline) != 2 || item.Timeline[1].Kind != bo.OrderExpiredEvent || item.Timeline[1].At != item.ExpiresAt {
		t.Fatal("expiry history", item)
	}
	if v := readDashboard(t, call, merchant); v.OrderCount != 3 || v.OpenCount != 1 || v.ProcessingCount != 0 || v.TodayPaidCount != 0 || v.TodayPaidUsd != "0.00" {
		t.Fatal("closed, expired or foreign order in totals", v)
	}
	_, raw = call("GET", manage+"?view=open", merchant, nil, 200, "OK")
	if json.Unmarshal(raw, &list) != nil || len(list.Items) != 1 || list.Items[0].Idx != first.Idx {
		t.Fatal("open drilldown", list)
	}
	// An accepted in-flight payment remains processing beyond checkout expiry.
	processing := orderFixture("processing")
	load("POST", manage, merchant, processing)
	if _, err := s.DB.Exec("UPDATE merchant_order SET state=?,created_at=UTC_TIMESTAMP(3)-INTERVAL 16 MINUTE,expires_at=UTC_TIMESTAMP(3)-INTERVAL 1 MINUTE WHERE order_no=?", bo.OrderProcessing, processing.OrderNo); err != nil {
		t.Fatal(err)
	}
	if v := readDashboard(t, call, merchant); v.OpenCount != 1 || v.ProcessingCount != 1 || v.TodayPaidCount != 0 {
		t.Fatal("processing counted as paid or expired", v)
	}
	_, raw = call("GET", manage+"?view=processing", merchant, nil, 200, "OK")
	if json.Unmarshal(raw, &list) != nil || len(list.Items) != 1 || list.Items[0].OrderNo != processing.OrderNo {
		t.Fatal("processing drilldown", list)
	}
	auth, err := s.Backoffice.Authenticate(ctx, bo.Merchant, merchant, "race")
	if err != nil {
		t.Fatal(err)
	}
	owner := bo.WithAuthorization(ctx, auth)
	var channels [2]chan error
	for i := range channels {
		channels[i] = make(chan error, 1)
		go func(ch chan error) {
			_, e := s.Backoffice.CreateOrder(owner, bo.OrderInput{OrderNo: "race", Title: "Same item", AmountUSD: "1", ValidMinutes: 15, Methods: []string{bo.OrderBalance}}, s.Config.Transfer)
			ch <- e
		}(channels[i])
	}
	for _, ch := range channels {
		if err := <-ch; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB.Exec("ALTER TABLE backoffice_audit ADD CONSTRAINT test_order_audit CHECK (reason<>'audit-fail' OR action NOT IN ('create_merchant_order','close_merchant_order'))"); err != nil {
		t.Fatal(err)
	}
	auditInput := orderFixture("audit-fail")
	call("POST", manage, merchant, auditInput, 500, "INTERNAL_ERROR")
	call("GET", manage+"/audit-fail", merchant, nil, 404, "NOT_FOUND")
	if _, err := s.DB.Exec("ALTER TABLE backoffice_audit DROP CHECK test_order_audit"); err != nil {
		t.Fatal(err)
	}
	load("POST", manage, merchant, auditInput)
	if _, err := s.DB.Exec("ALTER TABLE backoffice_audit ADD CONSTRAINT test_order_audit CHECK (reason<>'audit-fail' OR action<>'close_merchant_order')"); err != nil {
		t.Fatal(err)
	}
	call("POST", manage+"/audit-fail/close", merchant, nil, 500, "INTERNAL_ERROR")
	if current := load("GET", manage+"/audit-fail", merchant, nil); current.State != bo.OrderOpen {
		t.Fatal("failed close persisted", current)
	}
	if _, err := s.DB.Exec("ALTER TABLE backoffice_audit DROP CHECK test_order_audit"); err != nil {
		t.Fatal(err)
	}
	var count, after, audits int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM merchant_order WHERE order_no='race'").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM backoffice_audit WHERE action='create_merchant_order' AND reason='race' AND result='success'").Scan(&audits); err != nil || audits != 1 {
		t.Fatal(audits, err)
	}
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM ledger_voucher").Scan(&after); err != nil || after != vouchers {
		t.Fatal("order wrote ledger", vouchers, after, err)
	}
}
func checkPayerOrder(t *testing.T, s *shared.ServiceContext, user string, call orderHTTPCall) {
	t.Helper()
	for _, path := range []string{"combined-ton-returns", "authorize-combined-ton-return", "combined-base-returns", "quote-combined-base-return", "authorize-combined-base-return", "combined-sol-returns", "quote-combined-sol-return", "authorize-combined-sol-return", "preview-combined-sol", "preview-combined-base-eth", "preview-combined-base-usdc", "offer-combined-base-eth", "reserve-combined-base-eth", "prepare-combined-base-eth-signing", "authorize-combined-base-eth", "release-combined-base-eth", "offer-combined-base-usdc", "reserve-combined-base-usdc", "prepare-combined-base-usdc-signing", "authorize-combined-base-usdc", "release-combined-base-usdc", "preview-combined-usdc", "preview-combined-sol-token", "offer-combined-sol-token", "reserve-combined-sol-token", "release-combined-sol-token", "prepare-combined-sol-token-signing", "authorize-combined-sol-token", "offer-combined-usdc", "reserve-combined-usdc", "release-combined-usdc", "reserve-combined-sol", "prepare-combined-usdc-signing", "authorize-combined-usdc", "prepare-combined-sol-signing", "authorize-combined-sol", "release-combined-sol", "authorize-ton", "reserve-ton-fees", "release-ton-fees", "preview-ton", "preview-ton-usdt", "preview-nile-usdt", "preview-nile-trx", "preview-combined-nile-trx", "preview-combined-nile-usdt", "preview-combined-ton", "preview-combined-ton-usdt", "offer-combined-ton-usdt", "prepare-combined-ton-usdt-signing", "offer-combined-ton", "prepare-combined-ton-signing", "quote-sol", "quote-sol-usdc", "quote-sol-token", "authorize-sol", "quote-base-usdc", "authorize-base-usdc", "quote-base-eth", "authorize-base-eth"} {
		call("POST", "/v1/user/merchant-checkout/"+path, user, map[string]string{}, 403, "PERMISSION_DENIED")
	}
	for _, tc := range []struct{ no, state string }{{"shop-001", bo.OrderOpen}, {"close-test", bo.OrderClosed}, {"expiry-test", bo.OrderExpired}} {
		var token, web, tg string
		if err := s.DB.QueryRow("SELECT share_token,pay_url,telegram_url FROM merchant_order WHERE order_no=? ORDER BY id LIMIT 1", tc.no).Scan(&token, &web, &tg); err != nil {
			t.Fatal(err)
		}
		for _, code := range []string{token, web, tg, "order_" + token} {
			_, reply := call("POST", "/v1/user/merchant-checkout", user, map[string]string{"code": code, "amountUsd": "0.01"}, 200, "OK")
			var v types.MerchantCheckoutData
			if err := json.Unmarshal(reply, &v); err != nil || v.ShareToken != token || v.State != tc.state || v.AmountUsd != "12.50" || !slices.Contains(v.Methods, bo.OrderBalance) || strings.Contains(string(reply), "internal reference") || strings.Contains(string(reply), "orderNo") {
				t.Fatal("payer projection", v, err)
			}
		}
		call("POST", "/v1/user/merchant-checkout", user, map[string]string{"code": "https://other.example/#/checkout/" + token}, 400, "INVALID_ARGUMENT")
	}
}
