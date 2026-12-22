//go:build integration

package integration

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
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

func returnUSDCLogs(tx *types.Transaction, source common.Address, block string) []any {
	var logs []any
	add := func(index string, topics []string, data string) {
		logs = append(logs, map[string]any{
			"address": baseusdc.SepoliaContract, "blockHash": block, "blockNumber": "0x64", "transactionHash": tx.Hash().Hex(),
			"transactionIndex": "0x0", "logIndex": index, "removed": false, "topics": topics, "data": data,
		})
	}
	topic := func(a common.Address) string { return common.BytesToHash(a.Bytes()).Hex() }
	recipient, amount, direct := baseusdc.ParseTransfer(tx)
	if !direct {
		data := tx.Data()[4:]
		source = common.BytesToAddress(data[:32])
		recipient, amount = common.BytesToAddress(data[32:64]), new(big.Int).SetBytes(data[64:96])
		add("0x4", []string{baseusdc.AuthorizationUsedTopic.Hex(), topic(source), common.BytesToHash(data[160:192]).Hex()}, "0x")
	}
	add("0x5", []string{chainreceipt.ERC20TransferTopic, topic(source), topic(recipient)}, common.BigToHash(amount).Hex())
	return logs
}

func taggedReturnUSDC(t *testing.T, k *ecdsa.PrivateKey, to common.Address, quote string, n uint64, stamp int64) []byte {
	t.Helper()
	a := baseusdc.Authorization{From: crypto.PubkeyToAddress(k.PublicKey), To: to, Amount: big.NewInt(8765), ValidBefore: stamp + 600}
	copy(a.Nonce[:4], "DXR1")
	binary.BigEndian.PutUint64(a.Nonce[4:12], 4677764173951804)
	copy(a.Nonce[12:28], hexutil.MustDecode("0x"+quote))
	binary.BigEndian.PutUint32(a.Nonce[28:], uint32(n))
	sig, err := crypto.Sign(a.Digest().Bytes(), k)
	if err != nil {
		t.Fatal(err)
	}
	sig[64] += 27
	data, err := a.Data(hexutil.Encode(sig))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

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
	if success && *tx.To() == common.HexToAddress(baseusdc.SepoliaContract) {
		receipt["logs"] = returnUSDCLogs(tx, source, b)
	}
	block := raw(map[string]any{"hash": b, "number": "0x64", "parentHash": common.HexToHash("0x122").Hex(), "timestamp": hexutil.EncodeUint64(uint64(at)), "transactions": []string{tx.Hash().Hex()}})
	trace := raw(map[string]any{"from": source.Hex(), "to": tx.To().Hex(), "value": m["value"], "gas": m["gas"], "gasUsed": "0x5208", "input": m["input"], "type": "CALL"})
	return chainassets.BaseEvidence{Transaction: raw(m), Receipt: raw(receipt), Block: block, Finalized: block, OperatorFee: raw(common.Hash{}.Hex()), CallTrace: trace}
}

type baseReturnSource struct{ *baseReceiptSource }

// The normal RPC read omits the trace. Native transfers must fetch it explicitly.
func (s baseReturnSource) ReadBaseEvidence(context.Context, string, string) (chainassets.BaseEvidence, error) {
	e := s.proof
	e.CallTrace = nil
	return e, nil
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
	return baseReturnFeeRPC(t, from, nonce, nil)
}

func baseReturnFeeRPC(t *testing.T, from string, nonce *atomic.Uint64, simulateUSDC func(map[string]string) bool) *chainassets.Service {
	return baseTransferFeeRPC(t, from, nonce, simulateUSDC, false)
}

func baseTransferFeeRPC(t *testing.T, from string, nonce *atomic.Uint64, simulateUSDC func(map[string]string) bool, emptyRecipient bool) *chainassets.Service {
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
		case "eth_getBalance":
			out = "0xde0b6b3a7640000"
		case "eth_getCode":
			out = "0x"
		case "eth_estimateGas":
			out = "0x5208"
			// The control request sets a non-zero USDC balance via a state override.
			if emptyRecipient && len(q.Params) == 2 {
				out = hexutil.EncodeUint64(38000)
			}
		case "eth_call":
			out = "0x"
			var call map[string]string
			if err := json.Unmarshal(q.Params[0], &call); err != nil {
				t.Error(err)
				return
			}
			switch {
			case strings.EqualFold(call["to"], chainassets.BaseGasPriceOracle):
				out = common.Hash{}.Hex()
			case strings.EqualFold(call["to"], baseusdc.SepoliaContract):
				out = common.Hash{}.Hex()
				if strings.HasPrefix(call["data"], "0x70a08231") {
					if strings.HasSuffix(call["data"], strings.TrimPrefix(from, "0x")) {
						out = common.BigToHash(big.NewInt(100000000)).Hex()
					} else if !emptyRecipient || len(q.Params) == 3 {
						out = common.BigToHash(big.NewInt(1)).Hex()
					}
				} else if simulateUSDC == nil || simulateUSDC(call) {
					out = common.BigToHash(big.NewInt(1)).Hex()
				}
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
	quotes.BaseUSDC = quotes.BaseETH
	quotes.BaseUSDCExecutionWindow = time.Minute
	quotes.Assets = append(quotes.Assets, chainassets.DepositQuoteRate{AssetID: baseusdc.AssetID, USDPerCoin: "0.98", EstimatedGas: "0"})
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

func TestCombinedBaseReturn(t *testing.T)     { checkCombinedBaseReturn(t, chainassets.BaseSepoliaETH) }
func TestCombinedBaseUSDCReturn(t *testing.T) { checkCombinedBaseReturn(t, baseusdc.AssetID) }

func checkCombinedBaseReturn(t *testing.T, asset string) {
	token := asset == baseusdc.AssetID
	otherAsset, kind, idx := baseusdc.AssetID, chainreceipt.EVMValue, 0
	if token {
		otherAsset, kind, idx = chainassets.BaseSepoliaETH, chainreceipt.EVMLog, 5
	}
	ctx := context.Background()
	schema := "combined_base_return"
	if token {
		schema = "combined_base_usdc_return"
	}
	db, users := userDatabase(t, schema)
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
	seedBaseReturnOrigin(t, db, share, chainassets.DepositPreview{AssetID: asset, MerchantOrderIdx: order, QuoteIdx: quote, CombinedBalanceUSD: "1.00", WalletAddress: wallet.Hex(), Recipient: collector.Hex(), FeePayer: collector.Hex()}, time.Unix(at-10, 0))
	var nonce atomic.Uint64
	chain := baseReturnFeeNode(t, collector.Hex(), &nonce)
	source := &baseReceiptSource{catalog: chain.Catalog()}
	relayer := generate()
	proofs := chainreceipt.NewBase(conn, tx, baseReturnSource{source})
	makeIncoming := func(k *ecdsa.PrivateKey, data string, n uint64, stamp int64) string {
		cid := big.NewInt(chainassets.BaseSepoliaChainID)
		message := &types.DynamicFeeTx{ChainID: cid, To: &collector, Nonce: n, Gas: 30000, GasFeeCap: big.NewInt(500000000), Value: big.NewInt(8765), Data: []byte(data)}
		if token {
			contract := common.HexToAddress(baseusdc.SepoliaContract)
			message.To, message.Value, message.Gas = &contract, big.NewInt(0), 120000
			message.Data = baseusdc.TransferData(collector, big.NewInt(8765))
			if data != "" {
				message.Data = taggedReturnUSDC(t, k, collector, quote, n, stamp)
				k = relayer // Transaction sender and token owner need not coincide.
			}
		}
		signed, err := types.SignNewTx(k, types.LatestSignerForChainID(cid), message)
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
	if token {
		source.proof.Block = json.RawMessage(strings.ReplaceAll(string(e.Block), hexutil.EncodeUint64(uint64(at)), hexutil.EncodeUint64(uint64(at+600))))
		if _, err := proofs.RecordCombinedBaseReturn(ctx, hash); err == nil {
			t.Fatal("accepted expired transfer")
		}
		source.proof = e
		for _, pair := range [][2]string{{common.BigToHash(big.NewInt(8765)).Hex(), common.BigToHash(big.NewInt(8764)).Hex()}, {baseusdc.AuthorizationUsedTopic.Hex(), common.Hash{}.Hex()}, {quote + "00000004", quote + "00000005"}} {
			source.proof.Receipt = json.RawMessage(strings.ReplaceAll(string(e.Receipt), pair[0], pair[1]))
			if _, err := proofs.RecordCombinedBaseReturn(ctx, hash); err == nil {
				t.Fatal("accepted mismatched USDC proof", pair)
			}
		}
		source.proof = e
	}
	anchor := json.RawMessage(fmt.Sprintf(`{"hash":"%s","parentHash":"%s","number":"0x63","timestamp":"%s","transactions":[]}`, common.HexToHash("0x122").Hex(), common.HexToHash("0x121").Hex(), hexutil.EncodeUint64(uint64(at-20))))
	list, _ := json.Marshal([]json.RawMessage{e.Receipt})
	f := baseReturnHistory{&baseHistoryFake{baseReceiptSource: source, height: 100, anchor: anchor, block: e.Block, receipts: list}}
	attr := chainreceipt.NewAttribution(conn, chain.Catalog())
	listener := chainreceipt.NewBaseListener(db, f, proofs, attr)
	if ok, err := listener.Scan(ctx, otherAsset, 100); ok || err != nil {
		t.Fatal("other asset should not require history cursor", err)
	}
	if ok, err := listener.Scan(ctx, asset, 100); ok || err == nil {
		t.Fatal("late anchor skipped independent receipt")
	}
	for range 2 {
		ok, err := listener.Scan(ctx, asset, 99)
		if !ok || err != nil {
			t.Fatal("scan", err)
		}
	}
	if token {
		// Even if a generic verifier indexed the same log first, it cannot
		// be used to satisfy an unrelated single-use receive request.
		_, err := proofs.Record(ctx, chainreceipt.BaseRequest{Network: chainassets.BaseSepolia, AssetID: asset, Hash: hash, LogIndex: &idx, Recipient: collector.Hex(), Atoms: "8765"})
		check(err)
		rejectMerchantAttribution(t, db, kind, "independent", wallet.Hex(), collector.Hex(), asset, "8765", hash, idx)
	}
	if ok, err := listener.Process(ctx, time.Second); !ok || err != nil {
		t.Fatal("process", err)
	}
	if again, err := proofs.RecordCombinedBaseReturn(ctx, hash); err != nil || !again.Reused {
		t.Fatal("replay", err)
	}
	if !token {
		rejectMerchantAttribution(t, db, kind, "independent", wallet.Hex(), collector.Hex(), asset, "8765", hash, idx)
	}
	detail, probe := independentReview(t, &ledgerFixture{db, ledger, tx}, schema, hash)
	if detail.QuoteIdx != quote || detail.Asset != asset || detail.Position != int64(idx) || !strings.EqualFold(detail.Terms.WalletAddress, wallet.Hex()) {
		t.Fatal("Base incoming evidence", detail.QuoteIdx, detail.Asset, detail.Position)
	}
	rows, err := svc.List(ctx, 1, share)
	check(err)
	if len(rows) != 1 || rows[0].Hash != hash || !strings.EqualFold(rows[0].From, wallet.Hex()) || rows[0].AssetID != asset || rows[0].Amount != "8765" {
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
	if token {
		if _, err = svc.Sign(ctx, chain, send, limits, sponsor); err == nil {
			t.Fatal("signed USDC as wei")
		}
		limits.AmountWei, limits.USDCAtoms = "", "8764"
		if _, err = svc.Sign(ctx, chain, send, limits, sponsor); err == nil {
			t.Fatal("deducted from return principal")
		}
		limits.USDCAtoms = "8765"
	}
	mustExec(t, db, "UPDATE user_account SET balance=0.03 WHERE user_id=1")
	if _, err = svc.Sign(ctx, chain, send, limits, sponsor); err == nil {
		t.Fatal("signed without required USD")
	}
	mustExec(t, db, "UPDATE user_account SET balance=1 WHERE user_id=1")
	signed, err := svc.Sign(ctx, chain, send, limits, sponsor)
	check(err)
	probe.reject(t, signed.TxHash, 0)
	mustExec(t, db, "UPDATE base_payout SET created_at=created_at-INTERVAL 1 HOUR WHERE tx_hash=?", signed.TxHash)
	probe.assign(t, signed.TxHash)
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
			if p.TxHash != obs.hash || p.AssetId != asset || (!token && p.WeiAmount != "8765") || (token && (p.WeiAmount != "0" || p.TokenAtoms != "8765" || p.TransferLogIndex.Valid != success || success && p.TransferLogIndex.Int64 != 5)) {
				t.Fatal("refund changed")
			}
		}
	}
	observe(signed.SignedTx, false)
	probe.reject(t, signed.TxHash, 1)
	limits.PreviousHash = signed.TxHash
	if _, err = svc.Sign(ctx, chain, send, limits, sponsor); err == nil {
		t.Fatal("unreviewed failure retried")
	}
	check(svc.AssessFailure(ctx, hash, signed.TxHash, deposit.BaseGasOrdinary, "confirmed ordinary"))
	check(svc.AssessFailure(ctx, hash, signed.TxHash, deposit.BaseGasOrdinary, "confirmed ordinary"))
	nonce.Add(1)
	retry, err := svc.Sign(ctx, chain, send, limits, sponsor)
	check(err)
	mustExec(t, db, "UPDATE base_payout SET created_at=created_at-INTERVAL 1 HOUR WHERE tx_hash=?", retry.TxHash)
	probe.reject(t, signed.TxHash, 1)
	probe.assign(t, retry.TxHash)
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
	// that the original asset was returned, nor allow a second authorization.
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
	checkBaseReturnHistory(t, baseReturnReplay{
		asset: chainassets.BaseSepoliaETH, height: 71536065, quote: "437d8d8e10956115df8c10a37f5f2053",
		released: time.Date(2026, 12, 14, 6, 17, 39, 741106000, time.UTC),
		incoming: "0x04dab0e25b19c33c3523411471f0b936f909ea9e532cc984d1dc347cf5373e53",
		refund:   "0xfccd28fff8e06e9455429d2014530f2a5c63f31ef98a9c344151293b3717f53b",
		atoms:    "5000000000000", incomingFee: "143053881929", refundFee: "126348850075",
	})
}

func TestLiveCombinedBaseUSDCReturnHistory(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_BASE_USDC_RETURN_HISTORY") != "1" {
		t.Skip("opt-in read-only historical Base Sepolia USDC RPC")
	}
	index := 1
	checkBaseReturnHistory(t, baseReturnReplay{
		asset: baseusdc.AssetID, height: 71980342, quote: "25547d5dc57fbc0d30fb3b0a7dce0e2a",
		released: time.Date(2026, 12, 15, 6, 58, 26, 948476000, time.UTC),
		incoming: "0xbe38d11681114ec88cc77941bb7ea440cddc690b06adc9f0455db17caa899e45", incomingIndex: 6,
		refund: "0x973be51507ab98bb1a06396b20185401b127a7802ffd96a810969c7a69d4604b", refundIndex: &index,
		atoms: "10000", incomingFee: "532067767059", refundFee: "270287760322",
	})
}

type baseReturnReplay struct {
	asset, quote, incoming, refund string
	atoms, incomingFee, refundFee  string
	height                         int64
	released                       time.Time
	incomingIndex                  int
	refundIndex                    *int
}

// A public archive may return null for a historical transaction while still
// serving its receipt. Retry incomplete reads only, never conflicting evidence.
func readReturnHistory[T any](ctx context.Context, read func() (T, error)) (T, error) {
	for attempt := 1; ; attempt++ {
		value, err := read()
		if attempt >= 5 || !errors.Is(err, chainreceipt.ErrUnconfirmed) {
			return value, err
		}
		select {
		case <-ctx.Done():
			return value, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func checkBaseReturnHistory(t *testing.T, c baseReturnReplay) {
	const (
		collector = "0xa59C992Aa84657df4EbFF6F04E11a1632f6DB1FA"
		wallet    = "0xecd14F7586f5053CECae148Ae26309C2277D86A8"
	)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	schema, url := "base_return_history", "https://base-testnet.api.pocket.network"
	if c.asset == baseusdc.AssetID {
		schema, url = "usdc_return_history", "https://sepolia.base.org"
	}
	db, _ := userDatabase(t, schema)
	height, incoming := c.height, c.incoming
	q := chainassets.DepositPreview{
		AssetID: c.asset, MerchantOrderIdx: "04677764173951804", QuoteIdx: c.quote,
		CombinedBalanceUSD: "0.01", WalletAddress: wallet, Recipient: collector, FeePayer: collector,
	}
	seedBaseReturnOrigin(t, db, strings.Repeat("a", 32), q, c.released)
	cfg := chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: url}}}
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
	if err = json.Unmarshal(prev, &b); err != nil || b.Number != hexutil.EncodeUint64(uint64(height-1)) {
		t.Fatal("wrong prior block", err)
	}
	mustExec(t, db, "INSERT INTO base_receive_cursor(asset_id,height,block_hash) VALUES(?,?,?)", c.asset, height-1, b.Hash)
	if ok, e := listener.Scan(ctx, c.asset, height-1); e != nil || !ok {
		t.Fatal("discovery", e)
	}
	if ok, e := readReturnHistory(ctx, func() (bool, error) { return listener.Process(ctx, time.Second) }); e != nil || !ok {
		t.Fatal("verification", e)
	}
	var matched bool
	err = db.QueryRow(`SELECT COUNT(*)=1 FROM base_receive_candidate c JOIN chain_observed_transaction t ON t.signature=c.tx_hash
 JOIN chain_transfer_event e ON e.transaction_id=t.id JOIN merchant_combined_base_return r ON r.event_id=e.id
 WHERE c.combined_quote_idx=? AND c.tx_hash=? AND c.status='matched' AND r.eligibility='verified'`, q.QuoteIdx, incoming).Scan(&matched)
	if err != nil || !matched {
		t.Fatal("missing automatic match", err)
	}
	replay, err := readReturnHistory(ctx, func() (chainreceipt.Stored, error) { return service.RecordCombinedBaseReturn(ctx, incoming) })
	if err != nil || !replay.Reused || replay.Receipt.Event.Atoms != c.atoms || replay.Receipt.Event.Instruction != c.incomingIndex || replay.Receipt.Transaction.FeeAtoms != c.incomingFee {
		t.Fatal("incorrect incoming replay", err)
	}
	out, err := readReturnHistory(ctx, func() (chainreceipt.Receipt, error) {
		return chainreceipt.NewBaseVerifier(node).Verify(ctx, chainreceipt.BaseRequest{
			Network: chainassets.BaseSepolia, AssetID: q.AssetID, Hash: c.refund, LogIndex: c.refundIndex, Recipient: wallet, Atoms: replay.Receipt.Event.Atoms,
		})
	})
	if err != nil || !strings.EqualFold(out.Event.SourceOwner, collector) || out.Transaction.FeeAtoms != c.refundFee {
		t.Fatal("wrong finalized return or fee", err)
	}
}
