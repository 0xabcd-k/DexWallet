//go:build integration

package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	"github.com/0xabcd-k/DexWallet/backend/session"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type solTestLimit struct{}

func (solTestLimit) Allow(context.Context, int64) error { return nil }

func checkSolOrderHTTP(t *testing.T, s *shared.ServiceContext, token, central string, call func(string, string, string, any, int, string) (http.Header, json.RawMessage)) {
	t.Helper()
	pub, sk, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	payer, sponsor, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var height, fee atomic.Int64
	height.Store(100)
	fee.Store(10000)
	var simFail atomic.Bool
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string
			Params []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		var result any
		switch req.Method {
		case "getGenesisHash":
			result = "EtWTRABZaYq6iMfeYKouRu166VU2xqa1wcaWoxPkrZBG"
		case "getLatestBlockhash":
			result = map[string]any{"value": chainassets.SolanaBlock{Blockhash: "F1VvomZpGxaB9taEwSuT1WwAaqP99RYjQXoEkodmvxhA", LastValidBlockHeight: 120}}
		case "getBlockHeight":
			result = height.Load()
		case "getFeeForMessage":
			result = map[string]any{"context": map[string]int{"slot": 5}, "value": fee.Load()}
		case "simulateTransaction":
			var wire []byte
			var config map[string]any
			if len(req.Params) != 2 || json.Unmarshal(req.Params[0], &wire) != nil || json.Unmarshal(req.Params[1], &config) != nil ||
				len(wire) < 130 || wire[0] != 2 || !bytes.Equal(wire[1:65], make([]byte, 64)) || !bytes.Contains(wire[129:], []byte("dexwallet:deposit:")) || config["replaceRecentBlockhash"] != false || config["sigVerify"] != false {
				t.Error("unexpected simulation")
				return
			}
			if !bytes.Equal(wire[65:129], make([]byte, 64)) && !ed25519.Verify(pub, wire[129:], wire[65:129]) {
				t.Error("wrong signer slot")
				return
			}
			var rejection any
			if simFail.Load() {
				rejection = "InsufficientFundsForFee"
			}
			result = map[string]any{"context": map[string]int{"slot": 5}, "value": map[string]any{"err": rejection}}
		default:
			t.Error("unexpected RPC", req.Method)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	defer rpc.Close()
	now := time.Now()
	cfg := chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: rpc.URL}}, DepositQuotes: &chainassets.DepositQuoteConfig{Version: "sign-test", AsOf: now.Unix() - 60, ValidUntil: now.Unix() + 300, SolanaSOLBeneficiary: true, SolanaSOLReviewAfter: time.Minute,
		SolanaSOL: &chainassets.SolanaDepositFeeConfig{FeePayer: base58.Encode(payer), Recipient: "7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5"}, Assets: []chainassets.DepositQuoteRate{{AssetID: "solana-devnet:sol", USDPerCoin: "100", EstimatedGas: "0"}}}}
	cfg.DepositQuotes.SolanaUSDC = cfg.DepositQuotes.SolanaSOL
	cfg.DepositQuotes.SolanaUSDCReviewAfter = time.Minute
	cfg.DepositQuotes.SolanaUSDCBeneficiary = true
	cfg.DepositQuotes.Assets = append(cfg.DepositQuotes.Assets, chainassets.DepositQuoteRate{AssetID: chainassets.SolanaDevnetUSDC, USDPerCoin: "1", EstimatedGas: "0.00001"})
	const testMint = "2ydN2Tr1FhRmJJcdqATsFCq5Q1t43bfRQD5tKfSxL7d5"
	const testAsset = chainassets.SolanaDevnetTestUSDTPrefix + testMint
	cfg.Networks[0].TestUSDTContract = testMint
	cfg.DepositQuotes.SolanaTestUSDT = cfg.DepositQuotes.SolanaSOL
	cfg.DepositQuotes.SolanaTestUSDTReviewAfter = time.Minute
	cfg.DepositQuotes.SolanaTestUSDTBeneficiary = true
	cfg.DepositQuotes.Assets = append(cfg.DepositQuotes.Assets, chainassets.DepositQuoteRate{AssetID: testAsset, USDPerCoin: "0.98", EstimatedGas: "0.00001"})
	chain, err := chainassets.New(cfg, solTestLimit{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	origChain, origQ, origO := s.ChainAssets, s.DepositConfirmations, s.SolDepositOrders
	defer func() { s.ChainAssets, s.DepositConfirmations, s.SolDepositOrders = origChain, origQ, origO }()
	conn := sqlx.NewSqlConnFromDB(s.DB)
	s.ChainAssets = chain
	s.DepositConfirmations = deposit.NewConfirmations(conn, s.Redis, s.Namespace)
	s.SolDepositOrders = deposit.NewSolOrders(conn, s.DepositConfirmations, s.Users, s.Tx, chain, s.Accounts)
	const path = "/v1/user/sol-deposit-orders/"
	beneficiaryIdx := ""
	newQuote := func() types.DepositQuoteData {
		req := types.DepositQuoteRequest{SupportsSolGasReserve: true, BeneficiaryIdx: beneficiaryIdx, AssetId: "solana-devnet:sol", TargetUsd: "1", WalletAddress: base58.Encode(pub)}
		if beneficiaryIdx != "" {
			req.GrossUsd, req.TargetUsd = "1", ""
		}
		_, raw := call("POST", "/v1/user/deposit-quotes/preview", token, req, 200, "OK")
		var q types.DepositQuoteData
		if err = json.Unmarshal(raw, &q); err != nil || len(q.SolOrderIdx) != 32 || q.BeneficiaryIdx != beneficiaryIdx {
			t.Fatal(q, err)
		}
		call("POST", "/v1/user/deposit-quotes/confirm", token, types.DepositQuoteConfirmRequest{QuoteIdx: q.QuoteIdx}, 200, "OK")
		return q
	}
	q, second := newQuote(), newQuote()
	if q.MessageSha256 == second.MessageSha256 || q.SolOrderIdx == second.SolOrderIdx {
		t.Fatal("two attempts share a signable message")
	}
	req := types.DepositQuoteConfirmRequest{QuoteIdx: q.QuoteIdx}
	sigReq := types.SolDepositAuthorizeRequest{SolFailureFeeCapUsd: q.SolFailureFeeCapUsd, QuoteIdx: q.QuoteIdx, UserSignature: strings.Repeat("1", 64)}
	call("POST", path+"authorize", token, sigReq, 404, "NOT_FOUND")
	simFail.Store(true)
	call("POST", path+"prepare", token, req, 422, "UNPROCESSABLE")
	simFail.Store(false)
	call("GET", path+q.QuoteIdx, token, nil, 404, "NOT_FOUND")
	call("POST", path+"prepare", central, req, 403, "PERMISSION_DENIED")
	call("GET", path+req.QuoteIdx, token, nil, 404, "NOT_FOUND")
	_, raw := call("POST", path+"prepare", token, req, 200, "OK")
	var order types.SolDepositOrderData
	if err = json.Unmarshal(raw, &order); err != nil || order.State != deposit.AwaitingSignature || order.MessageSha256 != q.MessageSha256 || order.OrderIdx != q.SolOrderIdx || order.LastValidBlockHeight != 120 || order.ReviewAfter != q.ExpiresAt+60000 {
		t.Fatal(order, err)
	}
	_, progress := call("GET", path+q.QuoteIdx, central, nil, 200, "OK")
	var centralOrder types.SolDepositOrderData
	if err = json.Unmarshal(progress, &centralOrder); err != nil || centralOrder.OrderIdx != order.OrderIdx || centralOrder.State != deposit.AwaitingSignature || bytes.Contains(progress, []byte(`"messageBase64"`)) {
		t.Fatal("central client must see the original progress without the signing message", err)
	}
	msg, _ := base64.StdEncoding.DecodeString(order.MessageBase64)
	if !bytes.HasSuffix(msg, []byte("dexwallet:deposit:"+order.OrderIdx)) {
		t.Fatal("missing order memo")
	}
	call("POST", path+"authorize", token, sigReq, 400, "INVALID_ARGUMENT")
	sigReq.UserSignature = base58.Encode(ed25519.Sign(sk, msg))
	height.Store(121)
	call("POST", path+"authorize", token, sigReq, 409, "CONFLICT")
	height.Store(100)
	fee.Add(1)
	call("POST", path+"authorize", token, sigReq, 409, "CONFLICT")
	fee.Add(-1)
	claims, uid, err := s.Tokens.Parse(token)
	if err != nil {
		t.Fatal(err)
	}
	var otherID, otherVersion int64
	if err := s.DB.QueryRow("SELECT id,auth_version FROM user WHERE id<>? AND status='active' LIMIT 1", uid).Scan(&otherID, &otherVersion); err != nil {
		t.Fatal(err)
	}
	other, _, err := s.Tokens.IssueForClient(otherID, otherVersion, session.TestAppClient)
	if err != nil {
		t.Fatal(err)
	}
	call("GET", path+q.QuoteIdx, other, nil, 404, "NOT_FOUND")
	call("POST", path+"authorize", other, sigReq, 404, "NOT_FOUND")
	if _, err := s.DB.Exec("UPDATE user SET payment_restricted_until=UTC_TIMESTAMP()+INTERVAL 1 DAY WHERE id=?", uid); err != nil {
		t.Fatal(err)
	}
	call("POST", path+"authorize", token, sigReq, 423, "PAYMENT_RESTRICTED")
	if _, err := s.DB.Exec("UPDATE user SET payment_restricted_until=NULL WHERE id=?", uid); err != nil {
		t.Fatal(err)
	}
	setDepositBlock := func(mask user.TransactionScope) {
		if _, err := s.DB.Exec("UPDATE user SET transaction_restrictions=? WHERE id=?", mask, uid); err != nil {
			t.Fatal(err)
		}
	}
	setDepositBlock(user.ChainDeposit)
	call("POST", path+"authorize", token, sigReq, 423, "TRANSACTION_RESTRICTED")
	setDepositBlock(0)
	call("POST", path+"authorize", central, sigReq, 403, "PERMISSION_DENIED")
	_, beforeAccept := call("GET", path+sigReq.QuoteIdx, token, nil, 200, "OK")
	var before types.SolDepositOrderData
	if err = json.Unmarshal(beforeAccept, &before); err != nil || before.State != deposit.AwaitingSignature || before.AcceptedAt != 0 {
		t.Fatal("central request changed unsigned deposit order", err)
	}
	actor := user.Actor{UserID: uid, AuthVersion: claims.AuthVersion}
	type outcome struct {
		order deposit.SolOrder
		err   error
	}
	results := make(chan outcome, 4)
	for range cap(results) {
		go func() {
			o, e := s.SolDepositOrders.Authorize(context.Background(), actor, q.QuoteIdx, sigReq.UserSignature, sigReq.SolFailureFeeCapUsd)
			results <- outcome{o, e}
		}()
	}
	var at time.Time
	for range cap(results) {
		result := <-results
		if result.err != nil || !result.order.AcceptedAt.Valid {
			t.Fatal("concurrent acceptance", result.err)
		}
		if !at.IsZero() && !at.Equal(result.order.AcceptedAt.Time) {
			t.Fatal("acceptance time changed")
		}
		at = result.order.AcceptedAt.Time
	}
	setDepositBlock(user.ChainDeposit)
	_, accepted := call("POST", path+"authorize", token, sigReq, 200, "OK")
	setDepositBlock(0)
	var got types.SolDepositOrderData
	if err = json.Unmarshal(accepted, &got); err != nil || got.AcceptedAt <= 0 || got.State != deposit.Accepted {
		t.Fatal(got, err)
	}
	// The signature of the first order cannot authorize an equal payment with a different memo.
	call("POST", path+"prepare", token, types.DepositQuoteConfirmRequest{QuoteIdx: second.QuoteIdx}, 200, "OK")
	call("POST", path+"authorize", token, types.SolDepositAuthorizeRequest{SolFailureFeeCapUsd: second.SolFailureFeeCapUsd, QuoteIdx: second.QuoteIdx, UserSignature: sigReq.UserSignature}, 400, "INVALID_ARGUMENT")
	height.Store(121)
	for _, op := range []string{"get", "replay"} {
		var b json.RawMessage
		if op == "get" {
			_, b = call("GET", path+q.QuoteIdx, token, nil, 200, "OK")
		} else {
			_, b = call("POST", path+"authorize", token, sigReq, 200, "OK")
		}
		var replay types.SolDepositOrderData
		if json.Unmarshal(b, &replay) != nil || replay != got {
			t.Fatal(op, replay)
		}
	}
	// Keep an actual prepared attempt past its short offer deadline while the blockhash is still valid.
	height.Store(100)
	ctx := context.Background()
	short, err := chain.PreviewWalletDeposit(ctx, uid, q.AssetId, "1", q.WalletAddress)
	if err != nil {
		t.Fatal(err)
	}
	if err := deposit.OfferSolGasReserve(ctx, s.Accounts, uid, &short); err != nil {
		t.Fatal(err)
	}
	short.ExpiresAt = time.Now().Add(time.Second).UnixMilli()
	short, err = s.DepositConfirmations.Offer(ctx, uid, short)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DepositConfirmations.Confirm(ctx, uid, short.QuoteIdx); err != nil {
		t.Fatal(err)
	}
	pending, err := s.SolDepositOrders.Prepare(ctx, actor, short.QuoteIdx)
	if err != nil {
		t.Fatal(err)
	}
	message, _ := base64.StdEncoding.DecodeString(pending.MessageBase64)
	time.Sleep(time.Until(time.UnixMilli(short.ExpiresAt)))
	call("POST", path+"authorize", token, types.SolDepositAuthorizeRequest{SolFailureFeeCapUsd: short.SolFailureFeeCapUSD, QuoteIdx: short.QuoteIdx, UserSignature: base58.Encode(ed25519.Sign(sk, message))}, 409, "CONFLICT")
	pending, err = s.SolDepositOrders.Get(ctx, uid, short.QuoteIdx)
	if err != nil || pending.AcceptedAt.Valid || pending.UserSignature != "" {
		t.Fatal("expired order mutated", err)
	}

	// Drive the accepted HTTP order with a node that loses the first submission
	// and temporarily cannot find it in history. No replacement signature is allowed.
	height.Store(100)
	net := &solExecutionNode{Service: chain}
	terms := chainassets.SolDepositTerms{Recipient: q.SolRecipient, GrossLamports: 10010000, FeeLamports: 10000}
	worker := func(terms chainassets.SolDepositTerms) *deposit.SolExecution {
		e, err := deposit.NewSolExecution(conn, net, q.QuoteIdx, terms, sponsor)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	changed := terms
	changed.GrossLamports++
	if row, err := worker(changed).Step(ctx); err == nil || row.TxSignature.Valid {
		t.Fatal("wrong amount reached signer")
	}
	fee.Add(1)
	if row, err := worker(terms).Step(ctx); err == nil || row.TxSignature.Valid {
		t.Fatal("fee increase reached signer")
	}
	fee.Add(-1)
	signed, err := worker(terms).Step(ctx)
	if err != nil || signed.ExecutionState != deposit.SolSigned || signed.SponsorPolicy == "" || len(net.sends) != 0 {
		t.Fatal("persist-before-submit", err)
	}
	if _, err = worker(terms).Step(ctx); !errors.Is(err, errDroppedSolResponse) {
		t.Fatal("expected lost acknowledgement", err)
	}
	resent, err := worker(terms).Step(ctx)
	if err != nil || resent.ExecutionState != deposit.SolSubmitted || len(net.sends) != 2 || !bytes.Equal(net.sends[0], net.sends[1]) ||
		base58.Encode(net.sends[0][1:65]) != signed.TxSignature.String || !ed25519.Verify(payer, msg, net.sends[0][1:65]) {
		t.Fatal("resubmission replaced original wire", err)
	}
	height.Store(121)
	review, err := worker(terms).Step(ctx)
	if err != nil || review.ExecutionState != deposit.SolReview || len(net.sends) != 2 {
		t.Fatal("expired blockhash", err)
	}
	height.Store(100)
	if _, err = worker(terms).Step(ctx); err != nil || len(net.sends) != 2 {
		t.Fatal("review resumed broadcasting", err)
	}
	net.final = true
	failed, err := worker(terms).Step(ctx)
	if err != nil || failed.ExecutionState != deposit.SolFailed || failed.ActualLamportsFee != terms.FeeLamports {
		t.Fatal("missing late failed receipt", err)
	}
	if _, err = worker(changed).Step(ctx); err == nil {
		t.Fatal("terminal recovery accepted another amount")
	}
	_, raw = call("GET", path+q.QuoteIdx, token, nil, 200, "OK")
	var result types.SolDepositOrderData
	if err = json.Unmarshal(raw, &result); err != nil || result.TxSignature != signed.TxSignature.String || result.ExecutionState != deposit.SolFailed || result.ActualFeeLamports != terms.FeeLamports {
		t.Fatal("recovery lookup", result, err)
	}
	call("GET", path+q.QuoteIdx, other, nil, 404, "NOT_FOUND")
	if _, err = deposit.CreditSol(ctx, s.Tx, s.Accounts, q.QuoteIdx, s.UserIdx.Encode); !errors.Is(err, deposit.ErrSolNotFinalized) {
		t.Fatal("failed order could credit", err)
	}

	page := readPendingPage(t, call, central, "")
	foundFailure := false
	for _, row := range page.Items {
		if row.QuoteIdx == q.QuoteIdx && row.State == deposit.SolFailed {
			foundFailure = true
		}
		if row.QuoteIdx == short.QuoteIdx {
			t.Fatal("expired unsigned Solana order listed", row)
		}
	}
	if !foundFailure {
		t.Fatal("failed authorized order missing from uncredited history")
	}

	if page := businessHistory(t, call, token, "chain&status=failed&businessIdx="+q.SolOrderIdx); len(page.Items) != 1 || page.Items[0].QuoteIdx != q.QuoteIdx {
		t.Fatal("authorized failure absent from chain history", page)
	}
	// A separate owner begins with no balance or statement entries.
	res, err := s.DB.Exec("INSERT INTO user(nickname) VALUES('sol-credit-owner')")
	if err != nil {
		t.Fatal(err)
	}
	owner, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	viewer := token
	token, _, err = s.Tokens.IssueForClient(owner, 1, session.TestAppClient)
	if err != nil {
		t.Fatal(err)
	}
	// A keeps the signed payment record while only B receives a USD posting.
	recipient, err := s.DB.Exec("INSERT INTO user(nickname) VALUES('sol-beneficiary')")
	if err != nil {
		t.Fatal(err)
	}
	beneficiary, err := recipient.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	beneficiaryIdx, err = s.UserIdx.Encode(beneficiary)
	if err != nil {
		t.Fatal(err)
	}
	receiver, _, err := s.Tokens.IssueForClient(beneficiary, 1, session.TestAppClient)
	if err != nil {
		t.Fatal(err)
	}
	self, err := s.UserIdx.Encode(owner)
	if err != nil {
		t.Fatal(err)
	}
	const preview = "/v1/user/deposit-quotes/preview"
	call("POST", preview, token, types.DepositQuoteRequest{SupportsSolGasReserve: true, AssetId: q.AssetId, GrossUsd: "1", BeneficiaryIdx: self}, 400, "INVALID_ARGUMENT")
	call("POST", preview, token, types.DepositQuoteRequest{SupportsSolGasReserve: true, AssetId: "base-sepolia:usdc", GrossUsd: "1", BeneficiaryIdx: beneficiaryIdx}, 400, "INVALID_ARGUMENT")
	checkBeneficiaryPreview(t, s, token, beneficiaryIdx, call)
	_, estimate := call("POST", preview, token, types.DepositQuoteRequest{SupportsSolGasReserve: true, AssetId: chainassets.SolanaDevnetUSDC, GrossUsd: "1", BeneficiaryIdx: beneficiaryIdx}, 200, "OK")
	var tokenQuote types.DepositQuoteData
	if json.Unmarshal(estimate, &tokenQuote) != nil || tokenQuote.BeneficiaryIdx != beneficiaryIdx || tokenQuote.AssetId != chainassets.SolanaDevnetUSDC || tokenQuote.PayQuantity != "1" || tokenQuote.NetUsd != "0.99" {
		t.Fatal("beneficiary USDC estimate", tokenQuote)
	}
	_, estimate = call("POST", preview, token, types.DepositQuoteRequest{SupportsSolGasReserve: true, AssetId: testAsset, GrossUsd: "1", BeneficiaryIdx: beneficiaryIdx}, 200, "OK")
	if json.Unmarshal(estimate, &tokenQuote) != nil || tokenQuote.BeneficiaryIdx != beneficiaryIdx || tokenQuote.AssetId != testAsset || tokenQuote.PayQuantity != "1.020408" || tokenQuote.NetUsd != "0.99" {
		t.Fatal("beneficiary test USDT estimate", tokenQuote)
	}
	call("POST", preview, token, types.DepositQuoteRequest{SupportsSolGasReserve: true, AssetId: chainassets.SolanaDevnetTestUSDTPrefix + base58.Encode(pub), GrossUsd: "1", BeneficiaryIdx: beneficiaryIdx}, 400, "INVALID_ARGUMENT")
	success := newQuote()
	_, raw = call("POST", path+"prepare", token, types.DepositQuoteConfirmRequest{QuoteIdx: success.QuoteIdx}, 200, "OK")
	if err = json.Unmarshal(raw, &order); err != nil {
		t.Fatal(err)
	}
	msg, err = base64.StdEncoding.DecodeString(order.MessageBase64)
	if err != nil {
		t.Fatal(err)
	}
	authorize := types.SolDepositAuthorizeRequest{SolFailureFeeCapUsd: success.SolFailureFeeCapUsd, QuoteIdx: success.QuoteIdx, UserSignature: base58.Encode(ed25519.Sign(sk, msg))}
	if _, err = s.DB.Exec("UPDATE user SET status='disabled' WHERE id=?", beneficiary); err != nil {
		t.Fatal(err)
	}
	call("POST", path+"authorize", token, authorize, 404, "TRANSFER_RECIPIENT_UNAVAILABLE")
	if _, err = s.DB.Exec("UPDATE user SET status='active' WHERE id=?", beneficiary); err != nil {
		t.Fatal(err)
	}
	call("POST", path+"authorize", token, authorize, 200, "OK")
	if _, err = deposit.CreditSol(ctx, s.Tx, s.Accounts, success.QuoteIdx, s.UserIdx.Encode); !errors.Is(err, deposit.ErrSolNotFinalized) {
		t.Fatal("accepted order credited", err)
	}
	net.success = true
	beneficiaryTerms := terms
	beneficiaryTerms.GrossLamports = 10000000 // The beneficiary budget is exactly $1 at $100/SOL.
	run, err := deposit.NewSolExecution(conn, net, success.QuoteIdx, beneficiaryTerms, sponsor)
	if err != nil {
		t.Fatal(err)
	}
	if row, err := run.Step(ctx); err != nil || row.ExecutionState != deposit.SolSigned {
		t.Fatal("sign", err)
	}
	if row, err := run.Step(ctx); err != nil || row.ExecutionState != deposit.SolFinalized {
		t.Fatal("finalize", err)
	}
	processing := "chain&status=processing&businessIdx=" + success.SolOrderIdx
	if page := businessHistory(t, call, token, processing); len(page.Items) != 1 || page.Items[0].QuoteIdx != success.QuoteIdx || !page.Items[0].ForOther {
		t.Fatal("finality alone did not credit USD", page)
	}
	checkSolCreditHTTP(t, s, success, token, receiver, viewer, call)
	credited := "chain&status=completed&businessIdx=" + success.SolOrderIdx
	if page := businessHistory(t, call, token, credited); len(page.Items) != 1 || page.Items[0].AmountUsd != success.NetUsd || page.Items[0].BusinessType != "deposit" {
		t.Fatal("credited beneficiary receipt", page)
	}
	if page := businessHistory(t, call, receiver, credited); len(page.Items) != 0 {
		t.Fatal("revealed payer order to recipient", page)
	}
	if page := businessHistory(t, call, token, processing); len(page.Items) != 0 {
		t.Fatal("stale deposit", page)
	}
	const history = "/v1/user/sol-beneficiary-payments"
	for _, who := range []string{token, receiver, viewer} {
		_, raw = call("GET", history, who, nil, 200, "OK")
		var data types.BeneficiaryPaymentsData
		if err = json.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
		if who == token {
			if len(data.Items) != 1 || data.Items[0].QuoteIdx != success.QuoteIdx || data.Items[0].BeneficiaryIdx != beneficiaryIdx || data.Items[0].GrossUsd != "1.00" || data.Items[0].TargetUsd != success.NetUsd {
				t.Fatalf("payer records %+v", data)
			}
		} else if len(data.Items) != 0 {
			t.Fatal("foreign payment visible", data)
		}
	}
	call("GET", path+success.QuoteIdx, receiver, nil, 404, "NOT_FOUND")

	// The same account can discover its App order without knowing its quote ID.
	mini, _, err := s.Tokens.IssueForClient(owner, 1, session.CentralClient)
	if err != nil {
		t.Fatal(err)
	}
	beneficiaryIdx = ""
	own := newQuote()
	assertOwn := func(state string) {
		t.Helper()
		page := readPendingPage(t, call, mini, "")
		if len(page.Items) != 1 || page.Items[0].OrderIdx != own.SolOrderIdx || page.Items[0].QuoteIdx != own.QuoteIdx || page.Items[0].State != state {
			t.Fatal("self deposit status", state, page)
		}
	}
	assertOwn(deposit.AwaitingSignature)
	if page := businessHistory(t, call, token, "chain&businessIdx="+own.SolOrderIdx); len(page.Items) != 0 {
		t.Fatal("unsigned quote appeared as payment", page)
	}
	_, raw = call("POST", path+"prepare", token, types.DepositQuoteConfirmRequest{QuoteIdx: own.QuoteIdx}, 200, "OK")
	if err := json.Unmarshal(raw, &order); err != nil {
		t.Fatal(err)
	}
	msg, err = base64.StdEncoding.DecodeString(order.MessageBase64)
	if err != nil {
		t.Fatal(err)
	}
	call("POST", path+"authorize", token, types.SolDepositAuthorizeRequest{SolFailureFeeCapUsd: own.SolFailureFeeCapUsd, QuoteIdx: own.QuoteIdx, UserSignature: base58.Encode(ed25519.Sign(sk, msg))}, 200, "OK")
	assertOwn(deposit.Accepted)
	run, err = deposit.NewSolExecution(conn, net, own.QuoteIdx, terms, sponsor)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{deposit.SolSigned, deposit.SolFinalized} {
		if _, err := run.Step(ctx); err != nil {
			t.Fatal(err)
		}
		assertOwn(state)
	}
	for range 2 {
		if _, err := deposit.CreditSol(ctx, s.Tx, s.Accounts, own.QuoteIdx, s.UserIdx.Encode); err != nil {
			t.Fatal(err)
		}
	}
	if page := readPendingPage(t, call, mini, ""); len(page.Items) != 0 {
		t.Fatal("posted order still uncredited", page)
	}
	_, raw = call("GET", "/v1/user/account-entries?kind=usd_balance", mini, nil, 200, "OK")
	var bills types.AccountEntriesData
	if err := json.Unmarshal(raw, &bills); err != nil || len(bills.Entries) != 1 || bills.Entries[0].BusinessIdx != own.SolOrderIdx ||
		bills.Entries[0].DepositSource != "self" || bills.Entries[0].Amount != own.NetUsd {
		t.Fatal("self deposit missing from shared USD statement", bills, err)
	}
	firstPage := businessHistory(t, call, token, "chain&status=completed&limit=1")
	if len(firstPage.Items) != 1 || firstPage.Items[0].BusinessIdx != own.SolOrderIdx || firstPage.NextCursor == "" {
		t.Fatal("newest deposit", firstPage)
	}
	older := businessHistory(t, call, token, "chain&status=completed&limit=1&before="+firstPage.NextCursor)
	if len(older.Items) != 1 || older.Items[0].BusinessIdx != success.SolOrderIdx || older.NextCursor != "" {
		t.Fatal("earlier deposit", older)
	}
	for _, check := range []struct {
		credential, idx string
		want            int
	}{{mini, own.SolOrderIdx, 1}, {mini, own.QuoteIdx, 0}, {viewer, own.SolOrderIdx, 0}} {
		_, raw = call("GET", "/v1/user/account-entries?businessIdx="+check.idx, check.credential, nil, 200, "OK")
		if err := json.Unmarshal(raw, &bills); err != nil || len(bills.Entries) != check.want {
			t.Fatal("lookup by visible deposit order only", bills, err)
		}
	}
}

var errDroppedSolResponse = errors.New("test node dropped response")

type solExecutionNode struct {
	*chainassets.Service
	sends   [][]byte
	final   bool
	success bool
}

func (n *solExecutionNode) SubmitSolDeposit(_ context.Context, wire []byte) error {
	n.sends = append(n.sends, bytes.Clone(wire))
	if len(n.sends) == 1 {
		return errDroppedSolResponse
	}
	return nil
}
func (n *solExecutionNode) ObserveSolDeposit(_ context.Context, _ []byte, terms chainassets.SolDepositTerms) (chainassets.SolDepositObservation, error) {
	if n.final {
		return chainassets.SolDepositObservation{Seen: true, Finalized: true, Failed: !n.success, Slot: 99, Fee: terms.FeeLamports}, nil
	}
	return chainassets.SolDepositObservation{}, nil
}

func checkSolCreditHTTP(t *testing.T, s *shared.ServiceContext, q types.DepositQuoteData, token, receiver, viewer string, call func(string, string, string, any, int, string) (http.Header, json.RawMessage)) {
	t.Helper()
	ctx := context.Background()
	path := "/v1/user/sol-deposit-orders/" + q.QuoteIdx
	entries := func(tok string) []types.AccountEntry {
		_, body := call("GET", "/v1/user/account-entries?kind=usd_balance", tok, nil, 200, "OK")
		var page types.AccountEntriesData
		if err := json.Unmarshal(body, &page); err != nil {
			t.Fatal(err)
		}
		return page.Entries
	}
	// Force a failure after Post has written both lines and the balance.
	if _, err := s.DB.Exec("ALTER TABLE sol_deposit_order ADD CONSTRAINT test_block_sol_credit CHECK (credited_at IS NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := deposit.CreditSol(ctx, s.Tx, s.Accounts, q.QuoteIdx, s.UserIdx.Encode); err == nil || !strings.Contains(err.Error(), "test_block_sol_credit") {
		t.Fatal("missing injected rollback", err)
	}
	if _, err := s.DB.Exec("ALTER TABLE sol_deposit_order DROP CHECK test_block_sol_credit"); err != nil {
		t.Fatal(err)
	}
	if got := entries(receiver); len(got) != 0 {
		t.Fatal("partial bill after rollback", got)
	}
	_, body := call("GET", path, token, nil, 200, "OK")
	var pending types.SolDepositOrderData
	if err := json.Unmarshal(body, &pending); err != nil || pending.ExecutionState != deposit.SolFinalized || pending.CreditedUsd != "" || pending.CreditedAt != 0 {
		t.Fatal("premature credit", pending, err)
	}
	type credit struct {
		voucher, at int64
		err         error
	}
	results := make(chan credit, 8)
	for range cap(results) {
		go func() {
			o, err := deposit.CreditSol(ctx, s.Tx, s.Accounts, q.QuoteIdx, s.UserIdx.Encode)
			if err != nil {
				results <- credit{err: err}
				return
			}
			results <- credit{voucher: o.CreditVoucherId.Int64, at: o.CreditedAt.Time.UnixMilli()}
		}()
	}
	var first credit
	for range cap(results) {
		c := <-results
		if c.err != nil || c.voucher <= 0 || c.at <= 0 || first.voucher != 0 && c != first {
			t.Fatal("duplicate credit or failed recovery", first, c)
		}
		first = c
	}
	_, body = call("GET", path, token, nil, 200, "OK")
	var order types.SolDepositOrderData
	if err := json.Unmarshal(body, &order); err != nil || order.CreditedUsd != q.NetUsd || order.CreditedAt != first.at || order.OrderIdx != q.SolOrderIdx {
		t.Fatal("credit status", order, err)
	}
	if len(entries(token)) != 0 || order.BeneficiaryIdx != q.BeneficiaryIdx {
		t.Fatal("payer attribution", order)
	}
	bills := entries(receiver)
	if len(bills) != 1 || bills[0].BusinessIdx != order.OrderIdx || bills[0].BusinessType != "deposit" || bills[0].Direction != "in" || bills[0].Amount != q.NetUsd || bills[0].BalanceAfter != q.NetUsd {
		t.Fatal("credit statement", bills)
	}
	if bills[0].DepositSource != "from_other" || bills[0].DepositAssetId != q.AssetId {
		t.Fatalf("beneficiary credit receipt: %+v", bills[0])
	}
	_, body = call("GET", "/v1/user/accounts", receiver, nil, 200, "OK")
	var balances types.AccountBalancesData
	if err := json.Unmarshal(body, &balances); err != nil || balances.Accounts[0].Balance != q.NetUsd {
		t.Fatal("first balance", balances, err)
	}
	call("GET", path, viewer, nil, 404, "NOT_FOUND")
	for _, bill := range entries(viewer) {
		if bill.BusinessIdx == order.OrderIdx {
			t.Fatal("other user saw credit")
		}
	}
}
