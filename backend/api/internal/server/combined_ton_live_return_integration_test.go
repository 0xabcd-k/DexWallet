//go:build integration

package server

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/ton/jetton"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const independentTONNano = 1_000_000 // 0.001 test TON
const independentUSDTAtoms = 10_000  // 0.01 test USDT, more than the original fee allowance.

// This external W5 payment is independent of the canceled relay. Never build a
// second payment on a lost node response. Follow only the signed body hash.
func sendIndependentTON(t *testing.T, ctx context.Context, chain *chainassets.Service, q chainassets.DepositPreview, payer *wallet.Wallet) string {
	t.Helper()
	const attachedNano = 20_000_000
	const notifyNano = 1
	r, err := q.TONRelay(nil, nil)
	if err != nil || (r.Jetton != nil) != (q.AssetID == chainassets.TONDepositTestUSDT) || r.Sender != tonPreviewWallet || r.Recipient != tonPreviewTreasury || payer.Address().StringRaw() != r.Sender {
		t.Fatal("unexpected independent test wallets", err)
	}
	memo, err := wallet.CreateCommentCell("dexwallet:merchant:" + q.MerchantOrderIdx + ":" + q.QuoteIdx)
	if err != nil {
		t.Fatal(err)
	}
	payment := &tlb.InternalMessage{IHRDisabled: true, DstAddr: address.MustParseRawAddr(r.Recipient), Amount: tlb.FromNanoTONU(independentTONNano), Body: memo}
	if r.Jetton != nil {
		query, err := strconv.ParseUint(q.QuoteIdx[:16], 16, 64)
		if err != nil {
			t.Fatal(err)
		}
		body, err := tlb.ToCell(jetton.TransferPayload{QueryID: query, Amount: tlb.FromNanoTONU(independentUSDTAtoms), Destination: address.MustParseRawAddr(r.Recipient), ResponseDestination: payer.Address(), ForwardTONAmount: tlb.FromNanoTONU(notifyNano), ForwardPayload: memo})
		if err != nil {
			t.Fatal(err)
		}
		payment = &tlb.InternalMessage{IHRDisabled: true, Bounce: true, DstAddr: address.MustParseRawAddr(r.Jetton.SenderWallet), Amount: tlb.FromNanoTONU(attachedNano), Body: body}
	}
	msg := &wallet.Message{Mode: wallet.PayGasSeparately | wallet.IgnoreErrors, InternalMessage: payment}
	payer.GetSpec().(*wallet.SpecV5R1Final).SetSeqnoFetcher(func(context.Context, uint32) (uint32, error) { return q.TON.UserSeqno, nil })
	ext, err := payer.PrepareExternalMessageForMany(ctx, false, []*wallet.Message{msg})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := tlb.ToCell(ext)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := hex.EncodeToString(ext.Body.Hash())
	t.Logf("independent %s quote=%s order=%s dispatch=%s", q.AssetID, q.QuoteIdx, q.MerchantOrderIdx, dispatch)
	if err = chain.SubmitTON(ctx, chainassets.TONTestnet, wire.ToBOC()); err != nil {
		t.Log("independent submission unconfirmed", err)
	}
	for ctx.Err() == nil {
		time.Sleep(4 * time.Second)
		var e chainassets.TONEvidence
		if r.Jetton != nil {
			e, err = chain.ReadTONJettonSendEvidence(ctx, chainassets.TONTestnet, dispatch, chainassets.TONDepositTestMaster, r.Recipient)
		} else {
			e, err = chain.ReadTONSendEvidence(ctx, chainassets.TONTestnet, dispatch)
		}
		if err != nil {
			t.Log("independent receipt lookup", err)
			continue
		}
		if len(e.Transaction) == 0 {
			continue
		}
		var page struct{ Transactions []struct{ Hash string } }
		if err = json.Unmarshal(e.Transaction, &page); err != nil || len(page.Transactions) > 1 {
			t.Fatal("ambiguous independent receipt", err)
		}
		if len(page.Transactions) == 1 && page.Transactions[0].Hash != "" {
			return page.Transactions[0].Hash
		}
	}
	t.Fatal("track original independent dispatch", dispatch, ctx.Err())
	return ""
}

// Exercise payer liability for USDT and platform liability for native TON.
func checkLiveIndependentTON(t *testing.T, ctx context.Context, s *shared.ServiceContext, chain *chainassets.Service, ticket, share, emulator string, q chainassets.DepositPreview, userKey, sponsor ed25519.PrivateKey, call orderHTTPCall) {
	t.Helper()
	const testnetGlobalID = -3
	const prefix = "/v1/user/merchant-checkout/"
	jetton := q.AssetID == chainassets.TONDepositTestUSDT
	checkReleased := func(charged decimal.Decimal) {
		t.Helper()
		var intact bool
		if err := s.DB.QueryRow(`SELECT m.state='open' AND m.combined_ton_id IS NULL AND h.status='released' AND a.held_balance=0 AND a.balance=10-?
		FROM merchant_order m JOIN merchant_ton_fee_quote g ON g.order_id=m.id JOIN account_hold h ON h.id=g.principal_hold_id
		JOIN user_account a ON a.user_id=g.payer_id AND a.kind='usd_balance' WHERE g.quote_idx=?`, charged, q.QuoteIdx).Scan(&intact); err != nil || !intact {
			t.Fatal("original order or balance changed", err)
		}
	}
	checkReleased(decimal.Zero)
	payer, err := wallet.FromPrivateKeyWithOptions(userKey, wallet.ConfigV5R1Final{NetworkGlobalID: testnetGlobalID})
	if err != nil || q.TON == nil || jetton && q.GasUSDPerCoin != "625" || !jetton && q.AssetID != chainassets.TONTestnetNative || len(q.QuoteIdx) != 32 || hex.EncodeToString(sponsor.Public().(ed25519.PublicKey)) != q.TON.PlatformKey {
		t.Fatal("unexpected test payment terms or platform wallet", err)
	}
	// TON records whole seconds. Wait past the original release before signing.
	time.Sleep(6 * time.Second)
	incoming := sendIndependentTON(t, ctx, chain, q, payer)
	conn := sqlx.NewSqlConnFromDB(s.DB)
	svc := chainreceipt.NewTON(conn, s.Tx, chain)
	review := chainreceipt.TONReturnReview{QuoteIdx: q.QuoteIdx, Hash: incoming, FeeCapNano: 4_000_000, Reviewer: "testnet", Reason: "independent payment after release", ApproveUntil: time.Now().Add(5 * time.Minute).Unix()}
	due := int64(independentTONNano)
	if jetton {
		due = independentUSDTAtoms
		review.JettonAtoms, review.ReserveCapNano, review.Responsibility = due, 500_000, bm.CombinedReturnPayer
	} else {
		review.AmountNano, review.Responsibility = due, bm.CombinedReturnPlatform
	}
	var idx string
	for ctx.Err() == nil {
		idx, err = svc.ReviewCombinedReturn(ctx, review)
		if err == nil {
			break
		}
		t.Log("independent payment review", incoming, err)
		time.Sleep(4 * time.Second)
	}
	if idx == "" {
		t.Fatal("unverified independent receipt", incoming, err)
	}
	list := func() types.CombinedTonReturnData {
		t.Helper()
		_, data := call("POST", prefix+"combined-ton-returns", ticket, map[string]string{"shareToken": share}, 200, "OK")
		var rows types.CombinedTonReturnsData
		if err := json.Unmarshal(data, &rows); err != nil || len(rows.Items) != 1 || rows.Items[0].FeeQuoteIdx != idx {
			t.Fatal("independent return list", err)
		}
		return rows.Items[0]
	}
	row := list()
	if row.RefundAddress != tonPreviewWallet || row.Responsibility != review.Responsibility {
		t.Fatal("refund identity", row)
	}
	t.Logf("independent %s receipt=%s refund=%s", q.AssetID, row.IncomingHash, idx)
	if jetton {
		if row.Authorized || row.AmountUsdt != "0.010000" || row.AmountNano != "" || row.FeeCapUsd != "2.50" || row.ReserveCapNano != "500000" {
			t.Fatal("independent USDT terms", row)
		}
		a := types.CombinedTonReturnRequest{ShareToken: share, FeeQuoteIdx: idx, IncomingHash: row.IncomingHash, AmountUsdt: row.AmountUsdt, ReserveCapNano: row.ReserveCapNano, FeeCapUsd: row.FeeCapUsd, FeeRule: backoffice.TONJettonReturnCumulative}
		for range 2 {
			call("POST", prefix+"authorize-combined-ton-return", ticket, a, 200, "OK")
		}
	} else if !row.Authorized || row.AmountNano != strconv.FormatInt(due, 10) || row.AmountUsdt != "" || row.FeeCapUsd != "0.00" {
		t.Fatal("platform refund terms", row)
	}
	exec := deposit.NewTonExecution(conn, s.Tx, s.Accounts, chain)
	b := deposit.TonBudget{Sender: tonPreviewWallet, Recipient: tonPreviewTreasury, MaxGrossNano: review.AmountNano, MaxJettonAtoms: review.JettonAtoms, MaxFeeNano: review.FeeCapNano}
	c := awaitLiveMerchantReturn(t, ctx, exec, chain, idx, chainassets.TONDepositFeeConfig{PlatformWallet: tonPreviewTreasury, TonAPIURL: emulator}, b, sponsor, due)
	after := list()
	cost := c.FeeNano.Int64 + c.FundingNano.Int64
	want := decimal.Zero
	if jetton {
		want = decimal.New(cost, -9).Mul(decimal.RequireFromString(q.GasUSDPerCoin)).Truncate(2)
	}
	if c.SentJettonAtoms.Valid != jetton || after.AmountNano != row.AmountNano || c.FundingNano.Int64 > review.ReserveCapNano || cost > review.FeeCapNano || !c.ChargedUsd.Decimal.Equal(want) || after.ChargedUsd != want.StringFixed(2) || after.AmountUsdt != row.AmountUsdt || after.ReceiveHash != c.ReceiveHash.String || after.IncomingHash != row.IncomingHash {
		t.Fatal("independent receipt mismatch", after, want)
	}
	checkReleased(want)
	t.Logf("independent %s returned due=%d gain_nano=%d network=%d funding=%d charged=%s dispatch=%s receive=%s", q.AssetID, due, c.RecipientGainNano.Int64, c.FeeNano.Int64, c.FundingNano.Int64, want, c.BodyHash, c.ReceiveHash.String)
}
