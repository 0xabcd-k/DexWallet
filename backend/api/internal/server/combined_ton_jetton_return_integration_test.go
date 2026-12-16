//go:build integration

package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/ton/jetton"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/xssnick/tonutils-go/tvm/cell"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type independentJettonNode struct {
	*chainassets.Service
	incoming, outgoing chainassets.TONEvidence
	payer              json.RawMessage
}

func (n *independentJettonNode) ReadTONEvidence(_ context.Context, _, _, master, _ string) (chainassets.TONEvidence, error) {
	if master == "" {
		return chainassets.TONEvidence{Parent: n.payer}, nil
	}
	return n.incoming, nil
}

func (n *independentJettonNode) ReadTONJettonWithdrawalEvidence(context.Context, string, string) (chainassets.TONEvidence, error) {
	return n.outgoing, nil
}

func (n *independentJettonNode) ReadTONJettonWalletHistory(context.Context, string, uint64, uint64, int64) (*chainassets.TONJettonWalletHistory, error) {
	return nil, errors.New("unexpected wallet history request")
}

func (n *independentJettonNode) CheckMerchantReturn(_ context.Context, q chainassets.DepositPreview, due int64, _ chainassets.TONDepositFeeConfig, _ *chainassets.TONMerchantReturn) (chainassets.TONMerchantReturn, error) {
	if due != 4 || due != q.IndependentJettonAtoms || q.TONChangeBudget != "0.0031" || q.IndependentReserveCapNano != 120000 {
		return chainassets.TONMerchantReturn{}, errors.New("incorrect independent Jetton refund")
	}
	return chainassets.TONMerchantReturn{}, refundPreflight
}

// Model a separate W5 payment from recorded TON Center transactions. Both the
// original Jetton transfer and its forwarded message must carry the reference.
func (n *independentJettonNode) modelReceipt(t *testing.T, q chainassets.DepositPreview, hash, memo, forwarded string, at int64) {
	t.Helper()
	raw, err := os.ReadFile("../../../logic/chainreceipt/testdata/ton-jetton.json")
	if err != nil {
		t.Fatal(err)
	}
	var sample struct{ Evidence chainassets.TONEvidence }
	if err = json.Unmarshal(raw, &sample); err != nil {
		t.Fatal(err)
	}
	n.incoming = sample.Evidence
	n.payer = modeledTONReturn(t, hash, memo, at).Parent
	edit := func(page *json.RawMessage, key string, fn func(map[string]any)) {
		t.Helper()
		var data map[string][]map[string]any
		var fields map[string]json.RawMessage
		if e := json.Unmarshal(*page, &fields); e != nil {
			t.Fatal(e)
		}
		var rows []map[string]any
		if e := json.Unmarshal(fields[key], &rows); e != nil {
			t.Fatal(e)
		}
		fn(rows[0])
		data = map[string][]map[string]any{key: rows}
		*page, err = json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
	}
	content := func(c *cell.Cell) map[string]string {
		return map[string]string{"hash": base64.StdEncoding.EncodeToString(c.Hash()), "body": base64.StdEncoding.EncodeToString(c.ToBOC())}
	}
	from, to := address.MustParseRawAddr(q.WalletAddress), address.MustParseRawAddr(q.FeePayer)
	a, _ := wallet.CreateCommentCell(memo)
	b, _ := wallet.CreateCommentCell(forwarded)
	const query = 17
	const atoms = 4
	sent, err := tlb.ToCell(jetton.TransferPayload{QueryID: query, Amount: tlb.FromNanoTON(big.NewInt(atoms)), Destination: to, ResponseDestination: from, ForwardTONAmount: tlb.FromNanoTON(big.NewInt(1)), ForwardPayload: a})
	if err != nil {
		t.Fatal(err)
	}
	const internalTransfer = 0x178d4519
	received := cell.BeginCell().MustStoreUInt(internalTransfer, 32).MustStoreUInt(query, 64).MustStoreCoins(atoms).MustStoreAddr(from).MustStoreAddr(from).MustStoreCoins(1).MustStoreBoolBit(true).MustStoreRef(b).EndCell()
	edit(&n.incoming.Transaction, "transactions", func(tx map[string]any) {
		tx["hash"], tx["now"] = hash, at
		tx["in_msg"].(map[string]any)["message_content"] = content(received)
	})
	edit(&n.incoming.Parent, "transactions", func(tx map[string]any) {
		tx["now"] = at
		tx["in_msg"].(map[string]any)["message_content"] = content(sent)
		tx["out_msgs"].([]any)[0].(map[string]any)["message_content"] = content(received)
		edit(&n.payer, "transactions", func(w map[string]any) { w["trace_id"] = tx["trace_id"]; w["out_msgs"] = []any{tx["in_msg"]} })
	})
	edit(&n.incoming.Block, "blocks", func(block map[string]any) { block["gen_utime"] = strconv.FormatInt(at, 10) })
}

func checkCombinedJettonRefund(t *testing.T, s *shared.ServiceContext, payerID, sourceID int64, ticket, other string, call orderHTTPCall) {
	t.Helper()
	const share = "efd11d55922a411f9979b1ea788632cb"
	const prefix = "/v1/user/merchant-checkout/"
	ctx := context.Background()
	raw, err := os.ReadFile("../../../logic/chainreceipt/testdata/ton-merchant-usdt-return.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Original            chainassets.DepositPreview
		Plan                chainassets.TONMerchantReturn
		BodyHash, Signature string
		Evidence            chainassets.TONEvidence
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	q := f.Original
	q.CombinedBalanceUSD = "0.50"
	grant := backoffice.TONUSDTFeeOffer{AssetID: q.AssetID, FailureBudgetUSD: q.TONFailureFeeCapUSD, ChangeBudgetUSD: q.TONChangeCapUSD, MerchantTONUSDTPreview: chainassets.MerchantTONUSDTPreview{Execution: &q, OrderIdx: q.MerchantOrderIdx, AmountUSD: q.TargetUSD}}
	snapshot, err := json.Marshal(grant)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) int64 {
		t.Helper()
		r, e := s.DB.Exec(query, args...)
		if e != nil {
			t.Fatal(e)
		}
		id, e := r.LastInsertId()
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	oid := exec(`INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) SELECT merchant_id,'jetton-refund',merchant_name,title,13,15,'balance,combined',?,pay_url,'open',UTC_TIMESTAMP()+INTERVAL 15 MINUTE FROM merchant_order WHERE id=?`, share, sourceID)
	exec(`INSERT INTO merchant_ton_fee_quote(quote_idx,order_id,payer_id,snapshot_json,combined_balance_usd,expires_at) VALUES(?,?,?,?,0.50,UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE)`, q.QuoteIdx, oid, payerID, snapshot)
	reservation := types.MerchantTonReserveRequest{ShareToken: share, QuoteIdx: q.QuoteIdx, AssetId: q.AssetID, BalanceUsd: q.CombinedBalanceUSD, FailureBudgetUsd: q.TONFailureFeeCapUSD, ChangeBudgetUsd: q.TONChangeCapUSD}
	call("POST", prefix+"reserve-ton-fees", ticket, reservation, 200, "OK")
	conn := sqlx.NewSqlConnFromDB(s.DB)
	n := &independentJettonNode{Service: s.ChainAssets, outgoing: f.Evidence}
	svc := chainreceipt.NewTON(conn, s.Tx, n)
	// Match the recorded return's query ID to the modeled receipt for offline signature replay.
	hash := q.EmulatedMessageHash[:16] + strings.Repeat("e", 48)
	req := chainreceipt.TONReturnReview{QuoteIdx: q.QuoteIdx, Hash: hash, JettonAtoms: 4, FeeCapNano: 3100000, ReserveCapNano: 120000, Responsibility: bm.CombinedReturnPayer, Reviewer: "fixture", Reason: "separate USDT", ApproveUntil: time.Now().Add(time.Minute).Unix()}
	memo := "dexwallet:merchant:" + q.MerchantOrderIdx + ":" + q.QuoteIdx
	at := time.Now().Unix() + 2
	n.modelReceipt(t, q, hash, memo, memo, at)
	if _, e := svc.ReviewCombinedReturn(ctx, req); !errors.Is(e, chainreceipt.ErrReceiveConflict) {
		t.Fatal("refund before termination", e)
	}
	call("POST", prefix+"release-ton-fees", ticket, reservation, 200, "OK")
	n.modelReceipt(t, q, hash, memo, memo, at-60)
	if _, e := svc.ReviewCombinedReturn(ctx, req); !errors.Is(e, chainreceipt.ErrReceiveMismatch) {
		t.Fatal("early transfer", e)
	}
	n.modelReceipt(t, q, hash, memo+"0", memo, at)
	if _, e := svc.ReviewCombinedReturn(ctx, req); !errors.Is(e, chainreceipt.ErrReceiveMismatch) {
		t.Fatal("forwarded memo changed", e)
	}
	n.modelReceipt(t, q, hash, memo, memo, at)
	idx, err := svc.ReviewCombinedReturn(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if again, e := svc.ReviewCombinedReturn(ctx, req); e != nil || idx != again {
		t.Fatal("duplicate Jetton receipt", e)
	}
	worker := deposit.NewTonExecution(conn, s.Tx, s.Accounts, nil)
	b := deposit.TonBudget{Sender: q.WalletAddress, Recipient: q.FeePayer, MaxJettonAtoms: 4, MaxFeeNano: req.FeeCapNano}
	step := func() error {
		_, e := worker.StepMerchantReturn(ctx, n, idx, chainassets.TONDepositFeeConfig{}, b, nil)
		return e
	}
	if step() == nil {
		t.Fatal("refunded before authorization")
	}
	list := func() types.CombinedTonReturnData {
		_, data := call("POST", prefix+"combined-ton-returns", ticket, map[string]string{"shareToken": share}, 200, "OK")
		var rows types.CombinedTonReturnsData
		if err := json.Unmarshal(data, &rows); err != nil || len(rows.Items) != 1 {
			t.Fatal("list", err)
		}
		return rows.Items[0]
	}
	row := list()
	if row.AmountNano != "" || row.AmountUsdt != "0.000004" || row.FeeCapUsd != "3.87" || row.ReserveCapNano != "120000" || row.Authorized {
		t.Fatal(row)
	}
	auth := prefix + "authorize-combined-ton-return"
	a := types.CombinedTonReturnRequest{ShareToken: share, IncomingHash: hash, FeeQuoteIdx: idx, FeeCapUsd: row.FeeCapUsd, FeeRule: backoffice.TONReturnCumulative}
	call("POST", auth, ticket, a, 409, "CONFLICT")
	a.FeeRule, a.AmountUsdt, a.ReserveCapNano = backoffice.TONJettonReturnCumulative, row.AmountUsdt, "0"
	call("POST", auth, ticket, a, 409, "CONFLICT")
	a.ReserveCapNano = row.ReserveCapNano
	call("POST", auth, other, a, 404, "NOT_FOUND")
	for range 2 {
		call("POST", auth, ticket, a, 200, "OK")
	}
	if e := step(); !errors.Is(e, refundPreflight) {
		t.Fatal(e)
	}
	p := f.Plan
	exec(`INSERT INTO merchant_ton_change(quote_idx,seqno,valid_until,sent_nano,sent_jetton_atoms,platform_signature,body_hash,broadcast_at) VALUES(?,?,?,?,?,?,?,UTC_TIMESTAMP(3))`, idx, p.Seqno, p.ValidUntil, p.SentNano, p.JettonAtoms, f.Signature, f.BodyHash)
	for range 2 {
		if e := step(); e != nil {
			t.Fatal(e)
		}
	}
	row = list()
	if row.FundingNano != "105340" || row.NetworkNano != "2878211" || row.ChargedUsd != "3.72" || row.ReceiveHash == "" || row.AmountUsdt != "0.000004" {
		t.Fatal("wrong independent USDT settlement", row)
	}
	var intact bool
	if e := s.DB.QueryRow(`SELECT m.state='open' AND m.combined_ton_id IS NULL AND h.status='released' AND a.balance+a.held_balance=6.28 FROM merchant_order m JOIN merchant_ton_fee_quote g ON g.order_id=m.id JOIN account_hold h ON h.id=g.principal_hold_id JOIN user_account a ON a.user_id=g.payer_id AND a.kind='usd_balance' WHERE g.quote_idx=?`, q.QuoteIdx).Scan(&intact); e != nil || !intact {
		t.Fatal("USDT refund debited principal or repeated the fee", e)
	}
}
