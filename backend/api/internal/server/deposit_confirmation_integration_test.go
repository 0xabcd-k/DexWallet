//go:build integration

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/0xabcd-k/DexWallet/backend/session"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func checkDepositConfirmationHTTP(t *testing.T, s *shared.ServiceContext, token string, quote types.DepositQuoteData, call func(string, string, string, any, int, string) (http.Header, json.RawMessage)) {
	t.Helper()
	const confirm = "/v1/user/deposit-quotes/confirm"
	lookup := "/v1/user/deposit-quotes/" + quote.QuoteIdx
	input := types.DepositQuoteConfirmRequest{QuoteIdx: quote.QuoteIdx}
	if len(quote.QuoteIdx) != 32 || quote.MaxGas != quote.EstimatedGas {
		t.Fatal(quote)
	}
	claims, user, err := s.Tokens.Parse(token)
	if err != nil {
		t.Fatal(err)
	}
	var otherUser, version int64
	if err := s.DB.QueryRow("SELECT id,auth_version FROM user WHERE id<>? AND status='active' LIMIT 1", user).Scan(&otherUser, &version); err != nil {
		t.Fatal(err)
	}
	other, _, err := s.Tokens.IssueForClient(otherUser, version, session.TestAppClient)
	if err != nil {
		t.Fatal(err)
	}
	call("POST", confirm, "", input, 401, "UNAUTHENTICATED")
	central, _, err := s.Tokens.Issue(user, claims.AuthVersion)
	if err != nil {
		t.Fatal(err)
	}
	call("POST", confirm, central, input, 403, "PERMISSION_DENIED")
	call("GET", lookup, token, nil, 404, "NOT_FOUND")
	call("POST", confirm, other, input, 404, "NOT_FOUND")
	call("POST", confirm, token, types.DepositQuoteConfirmRequest{QuoteIdx: "bad"}, 400, "INVALID_ARGUMENT")

	ctx := context.Background()
	// Concurrent deliveries must all observe the same durable terms and admission time.
	results := make(chan deposit.Confirmation, 6)
	errs := make(chan error, cap(results))
	for range cap(results) {
		go func() {
			record, err := s.DepositConfirmations.Confirm(ctx, user, quote.QuoteIdx)
			results <- record
			errs <- err
		}()
	}
	var first deposit.Confirmation
	for range cap(results) {
		record := <-results
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
		if first.ConfirmedAt.IsZero() {
			first = record
		} else if first != record {
			t.Fatal("concurrent confirmations differ")
		}
	}
	if first.Quote.Recipient != "7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5" || first.Quote.GasUSDPerCoin != "100" || first.Quote.PayDecimals != 9 || first.Quote.RuleVersion != "http-fixture" {
		t.Fatal("lost execution terms", first)
	}
	// Pre-upgrade wallet offers could omit both the fee authorization and signing terms.
	for index, asset := range []string{chainassets.TRONNileTRX, chainassets.TONTestnetNative, chainassets.TONDepositTestUSDT} {
		staleIdx := fmt.Sprintf("%032x", 0x701+index)
		gasAsset := chainassets.TONTestnetNative
		if asset == chainassets.TRONNileTRX {
			gasAsset = asset
		}
		now := time.Now()
		cached, err := json.Marshal(chainassets.DepositPreview{QuoteIdx: staleIdx, AssetID: asset,
			GasAssetID: gasAsset, WalletFeePreview: true, QuotedAt: now.UnixMilli(), ExpiresAt: now.Add(time.Minute).UnixMilli()})
		if err != nil {
			t.Fatal(err)
		}
		key := fmt.Sprintf("%s:deposit_quote:preview:%d:%s", s.Namespace, user, staleIdx)
		if err := testRun.Record("redis", key); err != nil {
			t.Fatal(err)
		}
		if err := s.Redis.Set(ctx, key, cached, time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
		call("POST", confirm, token, types.DepositQuoteConfirmRequest{QuoteIdx: staleIdx}, 422, "UNPROCESSABLE")
		call("GET", "/v1/user/deposit-quotes/"+staleIdx, token, nil, 404, "NOT_FOUND")
	}
	// Simulate a restarted service with new offers disabled and no original cache or rate table.
	conn := sqlx.NewSqlConnFromDB(s.DB)
	s.DepositConfirmations = deposit.NewConfirmations(conn, nil, s.Namespace)
	for _, op := range []struct {
		method, path string
		input        any
	}{{"POST", confirm, map[string]any{"quoteIdx": quote.QuoteIdx, "maxGas": "99", "targetUsd": "99"}}, {"GET", lookup, nil}} {
		_, raw := call(op.method, op.path, token, op.input, 200, "OK")
		var stored types.ConfirmedDepositQuoteData
		if err := json.Unmarshal(raw, &stored); err != nil || stored.Quote != quote || stored.ConfirmedAt != first.ConfirmedAt.UnixMilli() {
			t.Fatal(stored, err)
		}
	}
	call("GET", lookup, other, nil, 404, "NOT_FOUND")
	call("POST", confirm, other, input, 404, "NOT_FOUND")
	// A stale cache entry must never admit a new confirmation once the database deadline passes.
	const late = "00000000000000000000000000000001"
	rows := model.NewDepositQuoteConfirmationModel(conn)
	if err := rows.ConfirmBeforeExpiry(ctx, late, user, "{}", time.Now().Add(-time.Minute).UTC(), time.Now().Add(-time.Second).UTC()); err != nil {
		t.Fatal(err)
	}
	call("GET", "/v1/user/deposit-quotes/"+late, token, nil, 404, "NOT_FOUND")
	call("POST", confirm, token, types.DepositQuoteConfirmRequest{QuoteIdx: late}, 404, "NOT_FOUND")
}

func checkBeneficiaryPreview(t *testing.T, s *shared.ServiceContext, token, beneficiaryIdx string, call func(string, string, string, any, int, string) (http.Header, json.RawMessage)) {
	t.Helper()
	now := time.Now().Unix()
	const tonNative = "ton-testnet:ton"
	const usdc = "base-sepolia:usdc"
	nileUSDT := chainassets.NileUSDT(chainassets.NileDepositUSDTContract).ID
	tonRoute := &chainassets.TONDepositFeeConfig{PlatformWallet: "0:100769e6dae579cfbc5ca1637c88d6c83a6c2195b3e571f1e35f20b45b2fa4d0", TonAPIURL: "http://127.0.0.1:1"}
	nileRoute := &chainassets.TRONDepositFeeConfig{Recipient: "TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH", ResourceOwner: "TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH"}
	quotes := &chainassets.DepositQuoteConfig{Version: "beneficiary-test", AsOf: now - 10, ValidUntil: now + 300,
		BaseUSDC:               &chainassets.BaseDepositFeeConfig{FeePayer: "0x1111111111111111111111111111111111111111", Recipient: "0x2222222222222222222222222222222222222222"},
		BaseETH:                &chainassets.BaseDepositFeeConfig{FeePayer: "0x1111111111111111111111111111111111111111", Recipient: "0x1111111111111111111111111111111111111111"},
		BaseETHExecutionWindow: time.Minute, BaseETHBeneficiary: true,
		TONNativeBeneficiary: true, TONNativeExecution: true, TONNative: tonRoute,
		TONTestUSDTBeneficiary: true, TONTestUSDTExecution: true, TONTestUSDT: tonRoute,
		TRONTRXExecution: true, TRONTRXBeneficiary: true,
		TRONTestUSDTExecution: true, TRONTestUSDTBeneficiary: true, TRONTestUSDT: nileRoute,
		TRONTRX:                 nileRoute,
		BaseUSDCExecutionWindow: time.Minute, BaseUSDCBeneficiary: true, Assets: []chainassets.DepositQuoteRate{
			{AssetID: chainassets.TONDepositTestUSDT, USDPerCoin: "1", EstimatedGas: "0.004"}, {AssetID: tonNative, USDPerCoin: "1", EstimatedGas: "0.001"}, {AssetID: chainassets.TRONNileTRX, USDPerCoin: "10", EstimatedGas: "0"}, {AssetID: nileUSDT, USDPerCoin: "0.98", EstimatedGas: "0"}, {AssetID: usdc, USDPerCoin: "1", EstimatedGas: "0.000001"}, {AssetID: chainassets.BaseSepoliaETH, USDPerCoin: "2000", EstimatedGas: "0.000001"},
		}}
	service, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: "http://127.0.0.1:1", TestUSDTContract: chainassets.TONDepositTestMaster}, {Network: chainassets.BaseSepolia, URL: "http://127.0.0.1:1"}, {Network: chainassets.TRONNile, URL: "http://127.0.0.1:1", TestUSDTContract: chainassets.NileDepositUSDTContract}}, DepositQuotes: quotes}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	original := s.ChainAssets
	s.ChainAssets = service
	defer func() { s.ChainAssets = original }()
	const path = "/v1/user/deposit-quotes/preview"
	req := types.DepositQuoteRequest{AssetId: usdc, TargetUsd: "1", BeneficiaryIdx: beneficiaryIdx}
	call("POST", path, token, req, 400, "INVALID_ARGUMENT")
	req.GrossUsd = "1"
	call("POST", path, token, req, 400, "INVALID_ARGUMENT")
	req.TargetUsd = ""
	_, raw := call("POST", path, token, req, 200, "OK")
	var q types.DepositQuoteData
	if err := json.Unmarshal(raw, &q); err != nil || q.AssetId != usdc || q.BeneficiaryIdx != beneficiaryIdx || q.GrossUsd != "1.00" || q.PayQuantity != "1" || q.NetUsd != "0.99" {
		t.Fatal("Base USDC beneficiary estimate", q, err)
	}
	req.AssetId = chainassets.BaseSepoliaETH
	_, raw = call("POST", path, token, req, 200, "OK")
	var eth types.DepositQuoteData
	if err := json.Unmarshal(raw, &eth); err != nil || eth.AssetId != req.AssetId || eth.BeneficiaryIdx != beneficiaryIdx || eth.PayQuantity != "0.0005" || eth.NetUsd != "0.99" {
		t.Fatal("Base ETH beneficiary estimate", eth, err)
	}
	req.AssetId = tonNative
	_, raw = call("POST", path, token, req, 200, "OK")
	var ton types.DepositQuoteData
	if err := json.Unmarshal(raw, &ton); err != nil || ton.AssetId != tonNative || ton.BeneficiaryIdx != beneficiaryIdx || ton.PayQuantity != "1" || ton.NetUsd != "0.99" {
		t.Fatal("TON beneficiary estimate", ton, err)
	}
	req.AssetId = chainassets.TONDepositTestUSDT
	_, raw = call("POST", path, token, req, 200, "OK")
	var jetton types.DepositQuoteData
	if err := json.Unmarshal(raw, &jetton); err != nil || jetton.AssetId != req.AssetId || jetton.BeneficiaryIdx != beneficiaryIdx || jetton.PayQuantity != "1" || jetton.NetUsd != "0.99" {
		t.Fatal("test Jetton beneficiary estimate", jetton, err)
	}
	call("GET", "/v1/user/ton-beneficiary-payments?includeFixtures=true", token, nil, 200, "OK")
	call("GET", "/v1/user/ton-beneficiary-payments", token, nil, 200, "OK")
	call("GET", "/v1/user/ton-beneficiary-payments?before=bad", token, nil, 400, "INVALID_ARGUMENT")
	req.AssetId = chainassets.TRONNileTRX
	_, raw = call("POST", path, token, req, 200, "OK")
	var trx types.DepositQuoteData
	if err := json.Unmarshal(raw, &trx); err != nil || trx.AssetId != req.AssetId || trx.BeneficiaryIdx != beneficiaryIdx || trx.PayQuantity != "0.1" || trx.NetUsd != "1.00" || trx.GasUsd != "0" {
		t.Fatal("Nile TRX beneficiary estimate", trx, err)
	}
	req.AssetId = nileUSDT
	_, raw = call("POST", path, token, req, 200, "OK")
	var nileToken types.DepositQuoteData
	if err := json.Unmarshal(raw, &nileToken); err != nil || nileToken.AssetId != req.AssetId || nileToken.BeneficiaryIdx != beneficiaryIdx || nileToken.PayQuantity != "1.020408" || nileToken.NetUsd != "1.00" || nileToken.GasUsd != "0" {
		t.Fatal("Nile USDT beneficiary estimate", nileToken, err)
	}
	call("GET", "/v1/user/tron-beneficiary-payments?includeFixtures=true", token, nil, 200, "OK")
	call("GET", "/v1/user/tron-beneficiary-payments", token, nil, 200, "OK")
	call("GET", "/v1/user/tron-beneficiary-payments?before=bad", token, nil, 400, "INVALID_ARGUMENT")
	_, raw = call("GET", "/v1/user/base-beneficiary-payments", token, nil, 200, "OK")
	var page types.BeneficiaryPaymentsData
	if err := json.Unmarshal(raw, &page); err != nil || page.Items == nil || len(page.Items) != 0 {
		t.Fatal("empty Base payer history", page, err)
	}
	call("GET", "/v1/user/base-beneficiary-payments?includeNative=true", token, nil, 200, "OK")
	call("GET", "/v1/user/base-beneficiary-payments?before=bad", token, nil, 400, "INVALID_ARGUMENT")
}
