//go:build integration

package integration

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func returnEvidence(t *testing.T, tx *types.Transaction, at int64, success bool) chainassets.BaseEvidence {
	t.Helper()
	source, err := types.Sender(types.LatestSignerForChainID(tx.ChainId()), tx)
	if err != nil {
		t.Fatal(err)
	}
	raw := func(v any) json.RawMessage {
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	b := common.HexToHash("0x123").Hex()
	var m map[string]any
	if err = json.Unmarshal(raw(tx), &m); err != nil {
		t.Fatal(err)
	}
	m["blockHash"], m["blockNumber"], m["transactionIndex"], m["from"] = b, "0x64", "0x0", source.Hex()
	status := "0x1"
	if !success {
		status = "0x0"
	}
	receipt := map[string]any{"type": "0x2", "blockHash": b, "blockNumber": "0x64", "transactionHash": tx.Hash().Hex(), "transactionIndex": "0x0", "status": status, "gasUsed": "0x5208", "effectiveGasPrice": "0xbebc200", "l1Fee": "0x0", "from": source.Hex(), "to": tx.To().Hex(), "logs": []any{}}
	block := raw(map[string]any{"hash": b, "number": "0x64", "parentHash": common.HexToHash("0x122").Hex(), "timestamp": hexutil.EncodeUint64(uint64(at)), "transactions": []string{tx.Hash().Hex()}})
	trace := raw(map[string]any{"from": source.Hex(), "to": tx.To().Hex(), "value": m["value"], "gas": m["gas"], "gasUsed": "0x5208", "input": m["input"], "type": "CALL"})
	return chainassets.BaseEvidence{Transaction: raw(m), Receipt: raw(receipt), Block: block, Finalized: block, OperatorFee: raw(common.Hash{}.Hex()), CallTrace: trace}
}

type baseReturnHistory struct{ *baseHistoryFake }

func (f baseReturnHistory) ReadBaseBlockCalls(context.Context, string) (json.RawMessage, error) {
	var m struct{ Hash string }
	if err := json.Unmarshal(f.proof.Transaction, &m); err != nil {
		return nil, err
	}
	return json.Marshal([]any{map[string]any{"txHash": m.Hash, "result": f.proof.CallTrace}})
}
func baseReturnFeeNode(t *testing.T, from string, nonce *atomic.Uint64) *chainassets.Service {
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Method string
			Params []json.RawMessage
		}
		if e := json.NewDecoder(r.Body).Decode(&q); e != nil {
			t.Error(e)
			return
		}
		const price = "0x1dcd6500"
		var out any
		switch q.Method {
		case "eth_chainId":
			out = "0x14a34"
		case "eth_getBlockByNumber":
			out = map[string]any{"hash": common.HexToHash("0x777").Hex(), "number": "0x123", "timestamp": hexutil.EncodeUint64(uint64(time.Now().Unix())), "baseFeePerGas": price}
		case "eth_feeHistory":
			out = map[string]any{"oldestBlock": "0x123", "baseFeePerGas": []string{price, price}, "reward": [][]string{{"0x0"}}}
		case "eth_getTransactionCount":
			out = hexutil.EncodeUint64(nonce.Load())
		case "eth_estimateGas":
			out = "0x5208"
		case "eth_call":
			out = "0x"
			if strings.Contains(string(q.Params[0]), chainassets.BaseGasPriceOracle) {
				out = common.Hash{}.Hex()
			}
		default:
			t.Errorf("unexpected RPC %s", q.Method)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": out})
	}))
	t.Cleanup(rpc.Close)
	now := time.Now().Unix()
	quotes := chainassets.DepositQuoteConfig{Version: "test", AsOf: now - 10, ValidUntil: now + 600, BaseETHExecutionWindow: time.Minute, BaseETH: &chainassets.BaseDepositFeeConfig{FeePayer: from, Recipient: from}, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.BaseSepoliaETH, USDPerCoin: "2000", EstimatedGas: "0"}}}
	node, err := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: rpc.URL}}, DepositQuotes: &quotes}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { node.Close() })
	return node
}

func seedBaseReturnOrigin(t *testing.T, db *sql.DB, share string, q chainassets.DepositPreview, released time.Time) {
	t.Helper()
	ctx := context.Background()
	tx := transaction.New(db)
	ledger := account.New(am.NewUserAccountModel(sqlx.NewSqlConnFromDB(db)))
	seedBaseMerchant(t, db)
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	mustExec(t, db, "INSERT INTO user_account(user_id,kind,balance) VALUES(1,'usd_balance',1.00)")
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
 VALUES(1,'return','Shop','Book',10,15,'combined',?,'https://example.test','open',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE)`, share)
	snapshot, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
		hold, err := ledger.Hold(ctx, session, account.HoldRequest{UserID: 1, BusinessType: account.BusinessCombinedBasePrincipal, BusinessID: 1, Amount: decimal.RequireFromString(q.CombinedBalanceUSD)})
		if err != nil {
			return err
		}
		if _, err = ledger.Release(ctx, session, hold, am.HoldCancelled); err != nil {
			return err
		}
		_, err = session.ExecCtx(ctx, `INSERT INTO merchant_combined_base_quote(quote_idx,order_id,payer_id,balance_usd,snapshot_json,state,expires_at,reserved_at,principal_hold_id)
 VALUES(?,1,1,?,?,'released',UTC_TIMESTAMP(3),UTC_TIMESTAMP(3)-INTERVAL 5 MINUTE,?)`, q.QuoteIdx, q.CombinedBalanceUSD, snapshot, hold)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "UPDATE account_hold SET resolved_at=?", released.UTC())
}

func TestCombinedBaseReturn(t *testing.T) {
	ctx := context.Background()
	db, users := userDatabase(t, "combined_base_return")
	conn, tx := sqlx.NewSqlConnFromDB(db), transaction.New(db)
	ledger := account.New(am.NewUserAccountModel(conn))
	svc := deposit.NewBaseReturns(conn, tx, ledger)
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	const share = "00000000000000000000000000000001"
	const order = "04677764173951804"
	const quote = "abcdef1234567890abcdef1234567890"
	const memo = "dexwallet:merchant:" + order + ":" + quote
	generate := func() *ecdsa.PrivateKey {
		k, e := crypto.GenerateKey()
		if e != nil {
			t.Fatal(e)
		}
		return k
	}
	sender, sponsor := generate(), generate()
	wallet := crypto.PubkeyToAddress(sender.PublicKey)
	collector := crypto.PubkeyToAddress(sponsor.PublicKey)
	at := time.Now().Unix() - 60
	seedBaseReturnOrigin(t, db, share, chainassets.DepositPreview{AssetID: chainassets.BaseSepoliaETH, MerchantOrderIdx: order, QuoteIdx: quote, CombinedBalanceUSD: "1.00", WalletAddress: wallet.Hex(), Recipient: collector.Hex(), FeePayer: collector.Hex()}, time.Unix(at-10, 0))
	var nonce atomic.Uint64
	chain := baseReturnFeeNode(t, collector.Hex(), &nonce)
	source := &baseReceiptSource{catalog: chain.Catalog()}
	proofs := chainreceipt.NewBase(conn, tx, source)
	makeIncoming := func(k *ecdsa.PrivateKey, data string, n uint64, stamp int64) string {
		cid := big.NewInt(chainassets.BaseSepoliaChainID)
		signed, err := types.SignNewTx(k, types.LatestSignerForChainID(cid), &types.DynamicFeeTx{ChainID: cid, To: &collector, Nonce: n, Gas: 30000, GasFeeCap: big.NewInt(500000000), Value: big.NewInt(8765), Data: []byte(data)})
		if err != nil {
			t.Fatal(err)
		}
		source.proof = returnEvidence(t, signed, stamp, true)
		return signed.Hash().Hex()
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	noClaim := makeIncoming(sender, "", 1, at)
	if _, err := proofs.RecordCombinedBaseReturn(ctx, noClaim); err == nil {
		t.Fatal("plain transfer inferred from same amount")
	}
	for n := 2; n < 4; n++ {
		k, stamp := sender, at-20
		if n == 2 {
			k, stamp = generate(), at
		}
		h := makeIncoming(k, memo, uint64(n), stamp)
		_, err := proofs.RecordCombinedBaseReturn(ctx, h)
		check(err)
		if svc.Review(ctx, h, bm.CombinedReturnPayer, "ops", "insufficient evidence") == nil {
			t.Fatal("accepted unverifiable source or timing")
		}
	}
	hash := makeIncoming(sender, memo, 4, at)
	e := source.proof
	anchor := json.RawMessage(fmt.Sprintf(`{"hash":"%s","parentHash":"%s","number":"0x63","timestamp":"%s","transactions":[]}`, common.HexToHash("0x122").Hex(), common.HexToHash("0x121").Hex(), hexutil.EncodeUint64(uint64(at-20))))
	list, _ := json.Marshal([]json.RawMessage{e.Receipt})
	f := baseReturnHistory{&baseHistoryFake{baseReceiptSource: source, height: 100, anchor: anchor, block: e.Block, receipts: list}}
	attr := chainreceipt.NewAttribution(conn, chain.Catalog())
	listener := chainreceipt.NewBaseListener(db, f, proofs, attr)
	const setAsset = "UPDATE merchant_combined_base_quote SET snapshot_json=JSON_SET(snapshot_json,'$.AssetID',?) WHERE quote_idx=?"
	mustExec(t, db, setAsset, baseusdc.AssetID, quote)
	if ok, err := listener.Scan(ctx, chainassets.BaseSepoliaETH, 100); ok || err != nil {
		t.Fatal("a released USDC order must not require an ETH history cursor", err)
	}
	mustExec(t, db, setAsset, chainassets.BaseSepoliaETH, quote)
	if ok, err := listener.Scan(ctx, chainassets.BaseSepoliaETH, 100); ok || err == nil {
		t.Fatal("late anchor skipped independent ETH receipt")
	}
	for range 2 {
		ok, err := listener.Scan(ctx, chainassets.BaseSepoliaETH, 99)
		if !ok || err != nil {
			t.Fatal("scan", err)
		}
	}
	if ok, err := listener.Process(ctx, time.Second); !ok || err != nil {
		t.Fatal("process", err)
	}
	if again, err := proofs.RecordCombinedBaseReturn(ctx, hash); err != nil || !again.Reused {
		t.Fatal("replay", err)
	}
	rejectMerchantAttribution(t, db, chainreceipt.EVMValue, "independent-eth", wallet.Hex(), collector.Hex(), chainassets.BaseSepoliaETH, "8765", hash, 0)
	rows, err := svc.List(ctx, 1, share)
	check(err)
	if len(rows) != 1 || rows[0].Hash != hash || rows[0].Amount != "8765" {
		t.Fatal("wrong payer receipt")
	}
	if others, e := svc.List(ctx, 2, share); e != nil || len(others) != 0 {
		t.Fatal("private return", e)
	}
	check(svc.Review(ctx, hash, bm.CombinedReturnPayer, "ops", "separate payer transfer"))
	if svc.Review(ctx, hash, bm.CombinedReturnPlatform, "ops", "changed") == nil {
		t.Fatal("decision changed")
	}
	check(svc.Quote(ctx, chain, actor, share, hash))
	r, err := svc.Find(ctx, hash)
	check(err)
	consent := func(cap, rule string) error {
		return svc.Authorize(ctx, users, actor, share, hash, r.FeeQuoteIdx.String, cap, rule)
	}
	if r.FeeCapUsd.Decimal.StringFixed(2) != "0.04" || consent("0.03", deposit.BaseReturnCumulative) == nil || consent("0.04", "") == nil {
		t.Fatal("incorrect cumulative fee consent")
	}
	check(svc.Quote(ctx, chain, actor, share, hash))
	if consent("0.04", deposit.BaseReturnCumulative) == nil {
		t.Fatal("obsolete quote reused")
	}
	r, err = svc.Find(ctx, hash)
	check(err)
	check(consent("0.04", deposit.BaseReturnCumulative))
	check(consent("0.04", deposit.BaseReturnCumulative))
	obs := changeObserver{&historicalBaseDeposit{}}
	send, err := chainsend.NewBase(conn, collector.Hex(), obs, chainreceipt.NewBase(conn, tx, obs))
	check(err)
	send.WithChangeSettlement(deposit.NewBaseExecution(conn, tx, ledger, nil).SettleMerchantChange)
	limits := deposit.BaseReturnLimits{IncomingHash: hash, AmountWei: "8765", MaxFeeWei: big.NewInt(30000000000000)}
	mustExec(t, db, "UPDATE user_account SET balance=0.03 WHERE user_id=1")
	if _, err = svc.Sign(ctx, chain, send, limits, sponsor); err == nil {
		t.Fatal("signed without required USD")
	}
	mustExec(t, db, "UPDATE user_account SET balance=1 WHERE user_id=1")
	signed, err := svc.Sign(ctx, chain, send, limits, sponsor)
	check(err)
	if svc.Quote(ctx, chain, actor, share, hash) == nil {
		t.Fatal("replaced consent after signing")
	}
	operator := int64(0)
	observe := func(wire string, success bool) {
		var tx types.Transaction
		check(tx.UnmarshalBinary(hexutil.MustDecode(wire)))
		obs.hash = tx.Hash().Hex()
		obs.e = returnEvidence(t, &tx, at, success)
		obs.e.OperatorFee = json.RawMessage(fmt.Sprintf(`"0x%064x"`, operator))
		for range 2 {
			p, e := svc.Observe(ctx, send, limits.IncomingHash)
			check(e)
			if p.TxHash != obs.hash || p.WeiAmount != "8765" {
				t.Fatal("refund changed")
			}
		}
	}
	observe(signed.SignedTx, false)
	limits.PreviousHash = signed.TxHash
	if _, err = svc.Sign(ctx, chain, send, limits, sponsor); err == nil {
		t.Fatal("unreviewed failure retried")
	}
	check(svc.AssessFailure(ctx, hash, signed.TxHash, deposit.BaseGasOrdinary, "confirmed ordinary"))
	check(svc.AssessFailure(ctx, hash, signed.TxHash, deposit.BaseGasOrdinary, "confirmed ordinary"))
	nonce.Add(1)
	retry, err := svc.Sign(ctx, chain, send, limits, sponsor)
	check(err)
	if retry.MerchantBudgetWei.String != "18900000000000" {
		t.Fatal("wrong remaining", retry.MerchantBudgetWei.String)
	}
	observe(retry.SignedTx, false)
	check(svc.AssessFailure(ctx, hash, retry.TxHash, deposit.BaseGasPlatformFault, "operator error"))
	limits.PreviousHash = retry.TxHash
	nonce.Add(1)
	final, err := svc.Sign(ctx, chain, send, limits, sponsor)
	check(err)
	if final.MerchantBudgetWei.String != retry.MerchantBudgetWei.String {
		t.Fatal("platform waste reduced payer budget")
	}
	observe(final.SignedTx, true)
	r, err = svc.Find(ctx, hash)
	check(err)
	if r.ChargedUsd.Decimal.StringFixed(2) != "0.01" || r.UsedWei != "8400000000000" || !r.ReturnedAt.Valid {
		t.Fatal("round once", r.UsedWei, r.ChargedUsd)
	}
	history, err := svc.Attempts(ctx, r)
	check(err)
	if len(history) != 3 || history[0].Hash != signed.TxHash || history[1].Hash != retry.TxHash || history[2].Hash != final.TxHash {
		t.Fatal("lost attempt history")
	}
	platform := makeIncoming(sender, memo, 5, at)
	_, err = proofs.RecordCombinedBaseReturn(ctx, platform)
	check(err)
	check(svc.Review(ctx, platform, bm.CombinedReturnPlatform, "ops", "platform fault"))
	if svc.Quote(ctx, chain, actor, share, platform) == nil {
		t.Fatal("platform charged payer")
	}
	nonce.Add(1)
	limits.IncomingHash, limits.PreviousHash = platform, ""
	p, err := svc.Sign(ctx, chain, send, limits, sponsor)
	check(err)
	observe(p.SignedTx, true)
	var ok bool
	check(db.QueryRow(`SELECT balance=0.99 AND held_balance=0 AND (SELECT COUNT(*) FROM merchant_payable)=0 AND (SELECT state FROM merchant_order)='open'
 AND (SELECT COUNT(*) FROM base_payout)=4 AND (SELECT COUNT(*) FROM merchant_combined_base_return WHERE returned_at IS NOT NULL)=2 FROM user_account WHERE user_id=1`).Scan(&ok))
	if !ok {
		t.Fatal("separate return affected merchant, principal or platform cost")
	}

	// A failed refund can spend the whole authorization. It does not prove
	// that the original ETH was returned, nor allow a second authorization.
	hash = makeIncoming(sender, memo, 6, at)
	_, err = proofs.RecordCombinedBaseReturn(ctx, hash)
	check(err)
	check(svc.Review(ctx, hash, bm.CombinedReturnPayer, "ops", "payer transfer"))
	check(svc.Quote(ctx, chain, actor, share, hash))
	r, err = svc.Find(ctx, hash)
	check(err)
	check(consent("0.04", deposit.BaseReturnCumulative))
	limits.IncomingHash, limits.PreviousHash = hash, ""
	nonce.Add(1)
	p, err = svc.Sign(ctx, chain, send, limits, sponsor)
	check(err)
	operator = 18900000000000
	observe(p.SignedTx, false)
	check(svc.AssessFailure(ctx, hash, p.TxHash, deposit.BaseGasOrdinary, "final failure"))
	limits.PreviousHash = p.TxHash
	if _, err = svc.Sign(ctx, chain, send, limits, sponsor); err == nil {
		t.Fatal("signed over exhausted budget")
	}
	r, err = svc.Find(ctx, hash)
	check(err)
	check(db.QueryRow("SELECT balance=0.95 AND held_balance=0 FROM user_account WHERE user_id=1").Scan(&ok))
	if !ok || r.ReturnedAt.Valid || r.ChargedUsd.Decimal.StringFixed(2) != "0.04" || r.UsedWei != r.FeeCapWei {
		t.Fatal("incorrect exhausted refund")
	}
}

// Replay the public Sepolia blocks against a private copy of the released
// order terms. This test has no signing key and cannot initiate a payout.
func TestLiveCombinedBaseReturnHistory(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_BASE_RETURN_HISTORY") != "1" {
		t.Skip("opt-in read-only historical Base Sepolia RPC")
	}
	const (
		height    = 71536065
		incoming  = "0x04dab0e25b19c33c3523411471f0b936f909ea9e532cc984d1dc347cf5373e53"
		refund    = "0xfccd28fff8e06e9455429d2014530f2a5c63f31ef98a9c344151293b3717f53b"
		collector = "0xa59C992Aa84657df4EbFF6F04E11a1632f6DB1FA"
		wallet    = "0xecd14F7586f5053CECae148Ae26309C2277D86A8"
	)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	db, _ := userDatabase(t, "base_return_history")
	q := chainassets.DepositPreview{
		AssetID: chainassets.BaseSepoliaETH, MerchantOrderIdx: "04677764173951804", QuoteIdx: "437d8d8e10956115df8c10a37f5f2053",
		CombinedBalanceUSD: "0.01", WalletAddress: wallet, Recipient: collector, FeePayer: collector,
	}
	seedBaseReturnOrigin(t, db, strings.Repeat("a", 32), q, time.Date(2026, 12, 14, 6, 17, 39, 741106000, time.UTC))
	cfg := chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: "https://base-testnet.api.pocket.network"}}}
	cfg.LoadEnvironment()
	node, err := chainassets.New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	conn := sqlx.NewSqlConnFromDB(db)
	service := chainreceipt.NewBase(conn, transaction.New(db), node)
	listener := chainreceipt.NewBaseListener(db, node, service, chainreceipt.NewAttribution(conn, node.Catalog()))

	// Resume immediately before the payment, without providing its hash to the scanner.
	prev, err := node.ReadBaseHistoryBlock(ctx, height-1)
	if err != nil {
		t.Fatal(err)
	}
	var b struct{ Hash, Number string }
	if err = json.Unmarshal(prev, &b); err != nil || b.Number != hexutil.EncodeUint64(height-1) {
		t.Fatal("wrong prior block", err)
	}
	mustExec(t, db, "INSERT INTO base_receive_cursor(asset_id,height,block_hash) VALUES(?,?,?)", chainassets.BaseSepoliaETH, height-1, b.Hash)
	if ok, e := listener.Scan(ctx, chainassets.BaseSepoliaETH, height-1); e != nil || !ok {
		t.Fatal("discovery", e)
	}
	if ok, e := listener.Process(ctx, time.Second); e != nil || !ok {
		t.Fatal("verification", e)
	}
	var matched bool
	err = db.QueryRow(`SELECT COUNT(*)=1 FROM base_receive_candidate c JOIN chain_observed_transaction t ON t.signature=c.tx_hash
 JOIN chain_transfer_event e ON e.transaction_id=t.id JOIN merchant_combined_base_return r ON r.event_id=e.id
 WHERE c.combined_quote_idx=? AND c.tx_hash=? AND c.status='matched' AND r.eligibility='verified'`, q.QuoteIdx, incoming).Scan(&matched)
	if err != nil || !matched {
		t.Fatal("missing automatic match", err)
	}
	replay, err := service.RecordCombinedBaseReturn(ctx, incoming)
	if err != nil || !replay.Reused || replay.Receipt.Event.Atoms != "5000000000000" || replay.Receipt.Transaction.FeeAtoms != "143053881929" {
		t.Fatal("incorrect incoming replay", err)
	}
	out, err := chainreceipt.NewBaseVerifier(node).Verify(ctx, chainreceipt.BaseRequest{
		Network: chainassets.BaseSepolia, AssetID: q.AssetID, Hash: refund, Recipient: wallet, Atoms: replay.Receipt.Event.Atoms,
	})
	if err != nil || !strings.EqualFold(out.Event.SourceOwner, collector) || out.Transaction.FeeAtoms != "126348850075" {
		t.Fatal("wrong finalized return or fee", err)
	}
}
