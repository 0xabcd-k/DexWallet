package backoffice

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/event"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	SolRefundPaying     = "paying"
	SolRefundFeeReview  = "fee_review"
	SolRefundRetryReady = "retry_ready"
	SolRefundExhausted  = "exhausted"
	SolFeeMerchant      = "merchant"
	SolFeePlatform      = "platform"
	solFeeNone          = "none"
	solAttemptPending   = "pending"
	solAttemptDelivered = "delivered"
	solAttemptFailed    = "failed"
	solAttemptAbsent    = "absent"
)

// SolPayouts has no access to a signing key. Only an explicit Sign call in the
// isolated Devnet tool supplies one. Background recovery consumes committed wires.
type SolPayouts struct {
	store         *store
	tx            *transaction.Runner
	accounts      *account.Service
	order, refund *idcodec.Codec
}

func (s *Service) SolPayouts() *SolPayouts {
	return &SolPayouts{s.store, s.tx, s.accounts, s.codecs[OrderRealm], s.codecs[SolRefundRealm]}
}

func NewDevnetSolPayouts(db *sql.DB, secret string) (*SolPayouts, error) {
	order, err := idcodec.New(secret, idcodec.MerchantOrder)
	if err != nil {
		return nil, err
	}
	refund, err := idcodec.New(secret, idcodec.MerchantSolRefund)
	if err != nil {
		return nil, err
	}
	conn := sqlx.NewSqlConnFromDB(db)
	return &SolPayouts{&store{conn: conn}, transaction.New(db), account.New(am.NewUserAccountModel(conn)), order, refund}, nil
}

func (s *SolPayouts) Find(ctx context.Context, idx string) (r bm.MerchantSolRefund, err error) {
	id, err := s.refund.Decode(idx)
	if err != nil {
		return r, err
	}
	err = s.store.conn.QueryRowCtx(ctx, &r, "SELECT * FROM merchant_sol_refund WHERE id=? AND submitted_at IS NOT NULL", id)
	return
}

func (s *SolPayouts) sender(chain *chainassets.Service, sender string) (*chainsend.Solana, error) {
	conn := s.store.conn
	executor, err := chainsend.NewSolana(conn, sender, chain, chainreceipt.New(conn, s.tx, chain))
	if err != nil {
		return nil, err
	}
	return executor.WithMerchantRefund(s), nil
}

// Sign uses the same lock order as review. A fresh signature remains private
// until the exact request, withdrawal attempt and non-cancellable state commit.
func (s *SolPayouts) Sign(ctx context.Context, chain *chainassets.Service, idx, previous string, key ed25519.PrivateKey, limit int64) (bm.MerchantSolRefund, error) {
	return s.SignWithFundingLimit(ctx, chain, idx, previous, key, limit, 0)
}

func (s *SolPayouts) SignWithFundingLimit(ctx context.Context, chain *chainassets.Service, idx, previous string, key ed25519.PrivateKey, limit, fundingLimit int64) (bm.MerchantSolRefund, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if len(key) != ed25519.PrivateKeySize || !key.Equal(ed25519.NewKeyFromSeed(key.Seed())) || base58.Encode(key.Public().(ed25519.PublicKey)) != r.Sender {
		return r, errors.New("original Devnet refund sponsor required")
	}
	if previous == "" && r.PayoutId.Valid {
		return r, nil
	}
	if !signable(r, previous) {
		return r, errors.New("not approved for this refund signature")
	}
	atoms := refundAtoms(r)
	plan, err := chain.SolReturnTransfer(ctx, r.AssetId, r.Sender, r.Recipient, atoms)
	if err != nil {
		return r, err
	}
	if plan.Fee <= 0 || plan.Fee > limit || plan.Fee > r.FeeCapLamports-r.MerchantLamports {
		return r, fmt.Errorf("SOL refund needs %d lamports, operator limit %d, remaining merchant limit %d", plan.Fee, limit, r.FeeCapLamports-r.MerchantLamports)
	}
	if plan.Funding > r.FundingCapLamports || plan.Funding > fundingLimit {
		return r, fmt.Errorf("token refund requires %d lamports for the original ATA, operator limit %d, merchant limit %d", plan.Funding, fundingLimit, r.FundingCapLamports)
	}
	sender, err := s.sender(chain, r.Sender)
	if err != nil {
		return r, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		order, e := m.lockRefundOrder(ctx, r.OrderId)
		if e != nil {
			return e
		}
		locked, e := m.lastSolRefund(ctx, r.OrderId, true)
		if e != nil {
			return e
		}
		if locked.Id != r.Id {
			return chainsend.ErrSolanaIntent
		}
		if locked.PayoutId != r.PayoutId && locked.PayoutId.Valid {
			return nil
		}
		if !signable(locked, previous) || locked.Sender != r.Sender || locked.Recipient != r.Recipient || locked.AssetId != r.AssetId || refundAtoms(locked) != atoms || plan.Funding > locked.FundingCapLamports ||
			plan.Fee > locked.FeeCapLamports-locked.MerchantLamports {
			return chainsend.ErrSolanaIntent
		}
		if _, e = m.verifySolSource(ctx, s.order, order, locked); e != nil {
			return e
		}
		var reserved bool
		if e = tx.QueryRowCtx(ctx, &reserved, "SELECT refund_held_usd>=? FROM merchant_payable WHERE merchant_id=? FOR UPDATE", refundHold(locked), order.MerchantId); e != nil {
			return e
		}
		if !reserved {
			return errors.New("missing merchant SOL refund reservation")
		}
		sig := base58.Encode(ed25519.Sign(key, plan.Message))
		if sig == previous {
			return errors.New("retry requires a fresh Devnet blockhash")
		}
		id, e := sender.InsertMerchantRefund(ctx, tx, r.Id, r.PayoutId.Int64, r.AssetId, r.Recipient, atoms, plan, sig)
		if e != nil {
			return e
		}
		if _, e = tx.ExecCtx(ctx, "INSERT INTO merchant_sol_refund_attempt(payout_id,refund_id,blockhash_slot) VALUES(?,?,?)", id, r.Id, plan.BlockhashSlot); e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_refund SET state=?,payout_id=?,payout_signature=? WHERE id=?", SolRefundPaying, id, sig, r.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return s.Find(ctx, idx)
}

func signable(r bm.MerchantSolRefund, previous string) bool {
	if previous == "" {
		return r.State == SolRefundApproved && !r.PayoutId.Valid
	}
	return r.State == SolRefundRetryReady && r.PayoutSignature == previous
}

func matchesPayout(r bm.MerchantSolRefund, p *pm.SolanaPayout) bool {
	if r.PayoutId.Int64 != p.Id || r.PayoutSignature != p.Signature || p.Sender != r.Sender || p.Recipient != r.Recipient || p.AssetId != r.AssetId || payoutAtoms(p) != refundAtoms(r) {
		return false
	}
	if mint, token := chainassets.SolanaTokenMint(p.AssetId); token {
		return p.Mint == mint && p.Lamports == "0"
	}
	return p.AssetId == chainassets.SolanaDevnetSOL && p.CreateAta == 0 && p.Mint == ""
}

func payoutAtoms(p *pm.SolanaPayout) string {
	if p.AssetId != chainassets.SolanaDevnetSOL {
		return p.TokenAtoms
	}
	return p.Lamports
}

func (s *SolPayouts) ValidatePayout(ctx context.Context, p *pm.SolanaPayout) error {
	var r bm.MerchantSolRefund
	if err := s.store.conn.QueryRowCtx(ctx, &r, "SELECT * FROM merchant_sol_refund WHERE payout_id=?", p.Id); err != nil {
		return err
	}
	if r.State != SolRefundPaying || !matchesPayout(r, p) {
		return chainsend.ErrSolanaIntent
	}
	return nil
}

// The payout receipt may have committed already. Terminal markers, the ledger,
// the payable and both merchant notifications must commit together.
func (s *SolPayouts) finish(ctx context.Context, p *pm.SolanaPayout, fee int64, outcome, evidence string) error {
	if fee < 0 || fee == 0 && outcome != solAttemptAbsent || p.AtaFundingLamports < 0 || (p.AtaFundingLamports != 0 && (p.CreateAta != 1 || outcome != solAttemptDelivered)) {
		return chainsend.ErrSolanaIntent
	}
	var orderID int64
	if err := s.store.conn.QueryRowCtx(ctx, &orderID, "SELECT order_id FROM merchant_sol_refund WHERE payout_id=?", p.Id); err != nil {
		return err
	}
	return s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		order, err := m.lockRefundOrder(ctx, orderID)
		if err != nil {
			return err
		}
		r, err := m.lastSolRefund(ctx, orderID, true)
		if err != nil {
			return err
		}
		if !matchesPayout(r, p) {
			return chainsend.ErrSolanaIntent
		}
		var a bm.MerchantSolRefundAttempt
		if err = tx.QueryRowCtx(ctx, &a, "SELECT * FROM merchant_sol_refund_attempt WHERE payout_id=? AND refund_id=? FOR UPDATE", p.Id, r.Id); err != nil {
			return err
		}
		if a.Outcome == outcome && a.NetworkFee == fee {
			return nil
		}
		if r.State != SolRefundPaying || a.Outcome != solAttemptPending {
			return chainsend.ErrSolanaIntent
		}
		sendState, recovery := chainsend.SolanaFailed, chainsend.RecoveryFailed
		var failure, scan sql.NullString
		scan = a.ScanJson
		bearer, state := "", SolRefundFeeReview
		switch outcome {
		case solAttemptFailed:
			failure = sql.NullString{String: evidence, Valid: true}
		case solAttemptAbsent:
			bearer, state = solFeeNone, SolRefundRetryReady
			scan = sql.NullString{String: evidence, Valid: true}
		case solAttemptDelivered:
			bearer = SolFeeMerchant
			sendState, recovery = chainsend.SolanaConfirmed, chainsend.RecoveryConfirmed
		default:
			return chainsend.ErrSolanaIntent
		}
		res, err := tx.ExecCtx(ctx, `UPDATE solana_payout SET state=?,ata_funding_lamports=?,recovery_state=?,recovery_lease_until=NULL,recovery_checked_at=UTC_TIMESTAMP(6),recovery_error=''
 WHERE id=? AND signature=? AND state IN (?,?)`, sendState, p.AtaFundingLamports, recovery, p.Id, p.Signature, chainsend.Signed, chainsend.Submitted)
		if err != nil {
			return err
		}
		if n, e := res.RowsAffected(); e != nil {
			return e
		} else if n != 1 {
			return chainsend.ErrSolanaIntent
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE merchant_sol_refund_attempt SET outcome=?,network_fee=?,fee_bearer=?,failure_json=?,scan_json=? WHERE payout_id=?", outcome, fee, bearer, failure, scan, p.Id); err != nil {
			return err
		}
		if outcome != solAttemptDelivered {
			_, err = tx.ExecCtx(ctx, "UPDATE merchant_sol_refund SET state=? WHERE id=?", state, r.Id)
			return err
		}
		original, err := m.verifySolSource(ctx, s.order, order, r)
		if err != nil {
			return err
		}
		return s.postRefund(ctx, tx, r, order, original, fee, p.AtaFundingLamports)
	})
}

func (s *SolPayouts) postRefund(ctx context.Context, tx sqlx.Session, r bm.MerchantSolRefund, o bm.MerchantOrder, original, fee, funding int64) error {
	rate, err := decimal.NewFromString(r.UsdPerSol)
	if err != nil {
		return err
	}
	// Sum in lamports before rounding. Actual fees beyond the authorized limit
	// remain on the attempt and cannot increase the merchant's debit.
	billable := r.MerchantLamports + min(fee, r.FeeCapLamports-r.MerchantLamports)
	charged := decimal.New(billable, -9).Mul(rate).Truncate(2)
	storage := decimal.New(min(funding, r.FundingCapLamports), -9).Mul(rate).Truncate(2)
	chainDebit := r.PrincipalUsd.Add(charged).Add(storage)
	amount := r.BalanceUsd.Add(chainDebit)
	entries := []account.Entry{
		{System: account.SystemMerchantPayable, Side: account.SideDebit, Amount: amount},
		{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: chainDebit},
	}
	// Credit the original balance only after delivery, in the same voucher as
	// merchant settlement. Retrying this transaction never needs a new payout.
	if r.CombinedAttemptId.Valid {
		entries = append(entries, account.Credit(o.SolPayerId.Int64, am.KindUSD, r.BalanceUsd))
	}
	hold := refundHold(r)
	voucher, err := s.accounts.Post(ctx, tx, account.Posting{
		Source: account.Source{Type: account.BusinessMerchantSolRefund, ID: r.Id, Action: account.ActionPost}, OriginalVoucherID: original,
		Entries: entries,
	})
	if err != nil {
		return err
	}
	res, err := tx.ExecCtx(ctx, `UPDATE merchant_payable SET refund_held_usd=refund_held_usd-?,balance_usd=balance_usd-?
 WHERE merchant_id=? AND refund_held_usd>=? AND balance_usd>=?`, hold, amount, o.MerchantId, hold, amount)
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil {
		return e
	} else if n != 1 {
		return errors.New("missing merchant SOL refund funds")
	}
	_, err = tx.ExecCtx(ctx, "UPDATE merchant_sol_refund SET state=?,merchant_lamports=?,charged_fee_usd=?,charged_funding_usd=?,voucher_id=?,returned_at=UTC_TIMESTAMP(6) WHERE id=?", RefundCompleted, billable, charged, storage, voucher, r.Id)
	if err != nil {
		return err
	}
	payment := event.MerchantPayment{MerchantID: o.MerchantId, PayerID: o.SolPayerId.Int64, VoucherID: voucher, AmountUSD: o.AmountUsd.StringFixed(2)}
	settlement := event.SolanaRefund{MerchantPayment: payment, RefundID: r.Id, Signature: r.PayoutSignature, DebitUSD: amount.StringFixed(2), FeeUSD: charged.StringFixed(2)}
	if r.PrincipalTokenAtoms > 0 {
		quantity := decimal.New(r.PrincipalTokenAtoms, -6).String()
		if r.AssetId == chainassets.SolanaDevnetUSDC {
			settlement.PrincipalUSDC = quantity
		} else {
			settlement.PrincipalTestUSDT, settlement.TestUSDTAssetID = quantity, r.AssetId
		}
		settlement.FundingUSD = storage.StringFixed(2)
	} else {
		settlement.PrincipalSOL = decimal.New(r.PrincipalLamports, -9).String()
	}
	if r.CombinedAttemptId.Valid {
		settlement.BalanceUSD = r.BalanceUsd.StringFixed(2)
	}
	return event.AppendMerchantSolRefund(ctx, tx, o.Id, settlement)
}

func (s *SolPayouts) SettlePayout(ctx context.Context, p *pm.SolanaPayout, proof chainreceipt.Receipt) error {
	t, e := proof.Transaction, proof.Event
	fee, err := strconv.ParseInt(t.FeeAtoms, 10, 64)
	if err != nil || t.Network != chainassets.SolanaDevnet || t.Signature != p.Signature || t.FeePayer != p.Sender || e.SourceOwner != p.Sender || e.RecipientOwner != p.Recipient || e.Atoms != payoutAtoms(p) || e.AssetID != p.AssetId {
		return chainsend.ErrSolanaIntent
	}
	return s.finish(ctx, p, fee, solAttemptDelivered, "")
}
func (s *SolPayouts) FailPayout(ctx context.Context, p *pm.SolanaPayout, proof *chainreceipt.SolanaPayoutFailure) error {
	f := proof.Facts()
	if f.Fee > math.MaxInt64 || f.Signature != p.Signature || f.Sender != p.Sender || f.Recipient != p.Recipient || f.Atoms != payoutAtoms(p) || f.Blockhash != p.Blockhash || f.AssetID != p.AssetId {
		return chainsend.ErrSolanaIntent
	}
	return s.finish(ctx, p, int64(f.Fee), solAttemptFailed, proof.EvidenceJSON())
}
