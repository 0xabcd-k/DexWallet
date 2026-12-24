package backoffice

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type TONSettlements struct{ svc *Service }

func (s *Service) TONSettlements() *TONSettlements { return &TONSettlements{s} }

func NewTONSettlements(db *sql.DB, secret string) (*TONSettlements, error) {
	s, err := settlementExecutionService(db, secret)
	if err != nil {
		return nil, err
	}
	return s.TONSettlements(), nil
}

func (s *TONSettlements) Find(ctx context.Context, idx string) (SolSettlement, error) {
	r, e := s.svc.readSolSettlement(ctx, idx)
	if e == nil && (r.Network != chainassets.TONTestnet || !chainassets.IsTONWithdrawalAsset(r.AssetId)) {
		return SolSettlement{}, chainsend.ErrConflict
	}
	return r, e
}

func tonSettlementSignable(r SolSettlement, previous string) bool {
	if !r.AcceptedQuoteId.Valid || !r.RequestedAt.Valid || !time.Now().Before(r.ExpiresAt) {
		return false
	}
	if previous == "" {
		return r.State == SettlementRequested && !r.TonIntentId.Valid
	}
	return r.State == SettlementRetryReady && r.TonIntentId.Valid && r.PayoutSignature == previous
}

// Re-emulate the fixed transfer, then lock the authorization before persisting
// the signed message. Signing is restricted to the isolated testnet tool.
func (s *TONSettlements) Sign(ctx context.Context, chain *chainassets.Service, idx, quote, previous string, key ed25519.PrivateKey, limit int64, tonAPI string) (SolSettlement, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if quote == "" || !s.svc.matchesSettlementQuote(r, quote) || limit <= 0 || len(key) != ed25519.PrivateKeySize {
		return r, chainsend.ErrInvalidRequest
	}
	if previous == "" && r.TonIntentId.Valid {
		return r, nil
	}
	if !tonSettlementSignable(r, previous) {
		return r, chainsend.ErrConflict
	}
	budget := min(r.FeeCapNano-r.UsedFeeNano, r.RequestFeeNano, limit)
	if budget <= 0 {
		return r, chainassets.ErrTONWithdrawalFeeBudget
	}
	cfg := chainassets.TONWithdrawalConfig{Treasury: r.Sender, TonAPIURL: tonAPI, FeeBudgetNano: budget, JettonFeeBudgetNano: budget}
	w := chainsend.Wallet{PublicKey: key.Public().(ed25519.PublicKey)}
	var plan chainassets.TONWithdrawalPreview
	var token chainassets.TONUSDTWithdrawalPreview
	if r.AssetId == chainassets.TONDepositTestUSDT {
		token, err = chain.CheckTONUSDTSettlement(ctx, cfg, r.Recipient, r.TonPublicKey, r.NetTokenAtoms)
		if err != nil {
			return r, err
		}
		if !tonUSDTSettlementAllowed(r, token, budget) {
			return r, chainsend.ErrConflict
		}
		w.SubwalletID, w.JettonMaster = token.Subwallet, chainassets.TONDepositTestMaster
		if r.ExpiresAt.Before(token.ExpiresAt) {
			token.ExpiresAt = r.ExpiresAt
		}
	} else {
		plan, err = chain.CheckTONSettlement(ctx, cfg, r.Recipient, r.TonPublicKey, r.SentNano)
		if err != nil {
			return r, err
		}
		if !tonSettlementAllowed(r, plan, budget) {
			return r, chainsend.ErrConflict
		}
		w.SubwalletID = plan.Subwallet
		if r.ExpiresAt.Before(plan.ExpiresAt) {
			plan.ExpiresAt = r.ExpiresAt
		}
	}
	send, err := chainsend.NewTON(chainsend.NewStore(s.svc.store.conn, s.svc.tx), w, nil, chain)
	if err != nil {
		return r, err
	}
	req := fmt.Sprintf("%s%d:%d", chainsend.MerchantSettlementPrefix, r.AcceptedQuoteId.Int64, r.TonIntentId.Int64)
	err = s.svc.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.svc.store.session(tx)
		if e := m.lockSettlementOwner(ctx, r.MerchantId); e != nil {
			return e
		}
		current, e := m.lockSolSettlement(ctx, r.Id)
		if e != nil {
			return e
		}
		if !sameSettlementTerms(r, current) {
			return chainsend.ErrConflict
		}
		if current.TonIntentId != r.TonIntentId && current.TonIntentId.Valid {
			return nil
		}
		if !tonSettlementSignable(current, previous) || budget > current.FeeCapNano-current.UsedFeeNano {
			return chainsend.ErrConflict
		}
		if e = m.verifySettlementHold(ctx, current); e != nil {
			return e
		}
		if _, e = verifySettlementConsent(ctx, tx, current); e != nil {
			return e
		}
		var id int64
		var hash string
		if r.AssetId == chainassets.TONDepositTestUSDT {
			id, hash, e = send.InsertMerchantJettonSettlement(ctx, tx, req, token, key)
		} else {
			id, hash, e = send.InsertMerchantSettlement(ctx, tx, req, plan, key)
		}
		if e != nil {
			return e
		}
		if _, e = tx.ExecCtx(ctx, "INSERT INTO merchant_ton_settlement_attempt(intent_id,settlement_id,quote_id,budget_nano) VALUES(?,?,?,?)", id, r.Id, r.AcceptedQuoteId.Int64, budget); e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement SET state=?,ton_intent_id=?,payout_signature=? WHERE id=?", SettlementPaying, id, hash, r.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return s.Find(ctx, idx)
}

func (s *TONSettlements) Advance(ctx context.Context, chain *chainassets.Service, idx, hash string, checkOnly bool) (SolSettlement, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if hash == "" || r.PayoutSignature != hash {
		return r, chainsend.ErrConflict
	}
	if r.State != SettlementPaying {
		return r, nil
	}
	conn, tx := s.svc.store.conn, s.svc.tx
	intent, err := pm.NewChainSendIntentModel(conn).FindOne(ctx, r.TonIntentId.Int64)
	if err != nil {
		return r, err
	}
	if intent.BodyHash != hash || !strings.HasPrefix(intent.RequestKey, chainsend.MerchantSettlementPrefix) {
		return r, chainsend.ErrConflict
	}
	pub, err := hex.DecodeString(intent.PublicKey)
	if err != nil {
		return r, err
	}
	w := chainsend.Wallet{PublicKey: pub, SubwalletID: uint32(intent.SubwalletId)}
	if r.AssetId == chainassets.TONDepositTestUSDT {
		w.JettonMaster = chainassets.TONDepositTestMaster
	}
	send, err := chainsend.NewTON(chainsend.NewStore(conn, tx), w, nil, chain)
	if err != nil {
		return r, err
	}
	send.WithMerchantSettlement(s.Settle, s.SettleUSDT, s.Fail)
	receipts := chainreceipt.NewTON(conn, tx, chain)
	if checkOnly {
		_, err = send.Reconcile(ctx, intent.RequestKey, receipts)
	} else {
		_, err = send.Step(ctx, intent.RequestKey, receipts)
	}
	if err != nil && !errors.Is(err, chainsend.ErrTONWithdrawalFailed) {
		return r, err
	}
	return s.Find(ctx, idx)
}

type tonSettlementCost struct {
	receipt                     string
	fee, storage, gain, funding int64
	jettonEvidence              string
	failure                     *chainreceipt.TONWithdrawalFailure
}

// Both callbacks are invoked only after the original signed message and
// finalized chain evidence have been matched by the TON executor.
func (s *TONSettlements) Settle(ctx context.Context, p *pm.ChainSendIntent, c chainreceipt.TONNativeWithdrawalCost) error {
	cost, err := nativeTONCost(p, c)
	if err != nil {
		return err
	}
	return s.record(ctx, p, cost)
}

func nativeTONCost(p *pm.ChainSendIntent, c chainreceipt.TONNativeWithdrawalCost) (tonSettlementCost, error) {
	fee, e1 := strconv.ParseInt(c.ChargeableNano, 10, 64)
	storage, e2 := strconv.ParseInt(c.StorageNano, 10, 64)
	gain, e3 := strconv.ParseInt(c.RecipientGainNano, 10, 64)
	sent, e4 := strconv.ParseInt(c.SentNano, 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || p.AssetId != chainassets.TONTestnetNative || gain <= 0 || gain > sent || p.AmountAtoms != c.SentNano || strconv.FormatInt(sent-gain, 10) != c.RecipientFeeNano {
		return tonSettlementCost{}, chainsend.ErrConflict
	}
	return tonSettlementCost{fee: fee, storage: storage, receipt: c.RecipientTx, gain: gain}, nil
}

func (s *TONSettlements) SettleUSDT(ctx context.Context, p *pm.ChainSendIntent, c chainreceipt.TONJettonWithdrawalCost) error {
	cost, err := jettonTONCost(p, c)
	if err != nil {
		return err
	}
	return s.record(ctx, p, cost)
}

func jettonTONCost(p *pm.ChainSendIntent, c chainreceipt.TONJettonWithdrawalCost) (tonSettlementCost, error) {
	fee, e1 := strconv.ParseInt(c.NetworkNano, 10, 64)
	storage, e2 := strconv.ParseInt(c.PlatformStorageNano, 10, 64)
	funding, e3 := strconv.ParseInt(c.FundingNano, 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || funding < 0 || p.AssetId != chainassets.TONDepositTestUSDT || c.BodyHash != p.BodyHash || c.Atoms != p.AmountAtoms || c.Evidence() == "" {
		return tonSettlementCost{}, chainsend.ErrConflict
	}
	return tonSettlementCost{receipt: c.RecipientTx, fee: fee, storage: storage, funding: funding, jettonEvidence: c.Evidence()}, nil
}

func (s *TONSettlements) Fail(ctx context.Context, p *pm.ChainSendIntent, f *chainreceipt.TONWithdrawalFailure) error {
	cost, err := failedTONCost(p, f)
	if err != nil {
		return err
	}
	return s.record(ctx, p, cost)
}

func failedTONCost(p *pm.ChainSendIntent, f *chainreceipt.TONWithdrawalFailure) (tonSettlementCost, error) {
	c := f.Facts()
	fee, e1 := strconv.ParseInt(c.FeeNano, 10, 64)
	storage, e2 := strconv.ParseInt(c.StorageNano, 10, 64)
	if e1 != nil || e2 != nil || c.AssetID != p.AssetId || c.Sender != p.Sender || c.Recipient != p.Recipient || c.Atoms != p.AmountAtoms || c.BodyHash != p.BodyHash {
		return tonSettlementCost{}, chainsend.ErrConflict
	}
	return tonSettlementCost{fee: fee, storage: storage, receipt: c.SenderTx, failure: f}, nil
}

func (s *TONSettlements) record(ctx context.Context, p *pm.ChainSendIntent, c tonSettlementCost) error {
	if p.Network != chainassets.TONTestnet || !chainassets.IsTONWithdrawalAsset(p.AssetId) || !strings.HasPrefix(p.RequestKey, chainsend.MerchantSettlementPrefix) || c.receipt == "" || c.fee < 0 || c.storage < 0 {
		return chainsend.ErrConflict
	}
	var id int64
	if err := s.svc.store.conn.QueryRowCtx(ctx, &id, "SELECT settlement_id FROM merchant_ton_settlement_attempt WHERE intent_id=?", p.Id); err != nil {
		return err
	}
	return s.svc.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		r, err := s.svc.store.session(tx).lockSolSettlement(ctx, id)
		if err != nil {
			return err
		}
		amount := r.SentNano
		if r.AssetId == chainassets.TONDepositTestUSDT {
			amount = r.NetTokenAtoms
		}
		if r.TonIntentId.Int64 != p.Id || r.PayoutSignature != p.BodyHash || r.Sender != p.Sender || r.Recipient != p.Recipient || r.AssetId != p.AssetId || strconv.FormatInt(amount, 10) != p.AmountAtoms {
			return chainsend.ErrConflict
		}
		a, err := lockTONSettlementAttempt(ctx, tx, r)
		if err != nil {
			return err
		}
		if a.ActualNano.Valid {
			if a.ActualNano.Int64 == c.fee && a.StorageNano == c.storage && a.FundingNano == c.funding && r.ActualGainNano == c.gain && a.FailureJson.Valid == (c.failure != nil) {
				return nil
			}
			return chainsend.ErrConflict
		}
		if r.State != SettlementPaying || a.BudgetNano > r.FeeCapNano-r.UsedFeeNano || c.fee > math.MaxInt64-r.NetworkFeeNano || c.storage > math.MaxInt64-r.PlatformStorageNano {
			return chainsend.ErrConflict
		}
		recovery, bearer := chainsend.RecoveryConfirmed, TONFeeMerchant
		var proof any
		shortfall := false
		if c.failure != nil {
			recovery, bearer = chainsend.RecoveryFailed, ""
			proof, shortfall = c.failure.EvidenceJSON(), c.failure.Facts().PlatformShortfall
		}
		if err = finishTONIntent(ctx, tx, p, recovery, c.receipt); err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE merchant_ton_settlement_attempt SET actual_nano=?,storage_nano=?,funding_nano=?,jetton_evidence=NULLIF(?,''),platform_shortfall=?,failure_json=?,fee_bearer=? WHERE intent_id=?", c.fee, c.storage, c.funding, c.jettonEvidence, shortfall, proof, bearer, p.Id); err != nil {
			return err
		}
		r.NetworkFeeNano += c.fee
		r.PlatformStorageNano += c.storage
		r.ActualGainNano, r.ActualFundingNano = c.gain, c.funding
		if c.failure != nil {
			_, err = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement SET state=?,network_fee_nano=?,platform_storage_nano=? WHERE id=?", SettlementFeeReview, r.NetworkFeeNano, r.PlatformStorageNano, id)
			return err
		}
		// Funding can change between emulation and finalization. Keep the
		// observed amount, but never charge a reserve without consent.
		billable := min(c.fee, a.BudgetNano)
		if r.EstimatedFundingNano > 0 {
			billable += min(c.funding, a.BudgetNano-billable)
		}
		return s.post(ctx, tx, r, SettlementSettled, billable)
	})
}

func lockTONSettlementAttempt(ctx context.Context, tx sqlx.Session, r SolSettlement) (a bm.MerchantTonSettlementAttempt, err error) {
	err = tx.QueryRowCtx(ctx, &a, "SELECT * FROM merchant_ton_settlement_attempt WHERE intent_id=? AND settlement_id=? AND quote_id=? FOR UPDATE", r.TonIntentId.Int64, r.Id, r.AcceptedQuoteId.Int64)
	return
}

type TONSettlementDecision struct{ Bearer, Operator, Reason, Next string }

func (s *TONSettlements) Assess(ctx context.Context, idx, hash string, d TONSettlementDecision) (SolSettlement, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	d.Operator, d.Reason = strings.TrimSpace(d.Operator), strings.TrimSpace(d.Reason)
	if hash == "" || d.Operator == "" || utf8.RuneCountInString(d.Operator) > 96 || !reasonOK(d.Reason) || (d.Bearer != TONFeeMerchant && d.Bearer != TONFeePlatform) || (d.Next != SettlementFailed && d.Next != SettlementRetryReady) {
		return r, chainsend.ErrInvalidRequest
	}
	err = s.svc.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		current, e := s.svc.store.session(tx).lockSolSettlement(ctx, r.Id)
		if e != nil {
			return e
		}
		if current.PayoutSignature != hash {
			return chainsend.ErrConflict
		}
		a, e := lockTONSettlementAttempt(ctx, tx, current)
		if e != nil {
			return e
		}
		if !a.ActualNano.Valid || !a.FailureJson.Valid {
			return errors.New("finalized nonpayment proof required")
		}
		if a.DecidedAt.Valid {
			if d.Bearer == a.FeeBearer && d.Operator == a.OperatorName && d.Reason == a.DecisionReason && current.State == d.Next {
				return nil
			}
			return chainsend.ErrConflict
		}
		if current.State != SettlementFeeReview {
			return chainsend.ErrConflict
		}
		var billable int64
		if d.Bearer == TONFeeMerchant {
			if a.PlatformShortfall != 0 {
				return errors.New("platform wallet shortfall cannot be charged to merchant")
			}
			billable = min(a.ActualNano.Int64, a.BudgetNano)
		}
		if _, e = tx.ExecCtx(ctx, `UPDATE merchant_ton_settlement_attempt SET fee_bearer=?,operator_name=?,decision_reason=?,decided_at=UTC_TIMESTAMP(6) WHERE intent_id=?`, d.Bearer, d.Operator, d.Reason, a.IntentId); e != nil {
			return e
		}
		return s.post(ctx, tx, current, d.Next, billable)
	})
	if err != nil {
		return r, err
	}
	return s.Find(ctx, idx)
}

// Charge only the difference from the amount already posted on this quote.
// Recipient costs come out of the delivered TON. Treasury storage is excluded.
func tonSettlementCharge(r SolSettlement, prices settlementPrices, delivered bool, fee int64) (int64, decimal.Decimal, error) {
	billable := min(fee, r.FeeCapNano-r.UsedFeeNano)
	total := decimal.New(r.UsedFeeNano+billable, -9).Mul(prices.ton)
	if delivered {
		if r.AssetId == chainassets.TONDepositTestUSDT {
			total = total.Add(decimal.New(r.NetTokenAtoms, -6).Mul(prices.token))
		} else {
			total = total.Add(decimal.New(r.SentNano, -9).Mul(prices.ton))
		}
	}
	previous := decimal.New(r.UsedFeeNano, -9).Mul(prices.ton).Truncate(2)
	debit := total.Truncate(2).Sub(previous)
	if billable < 0 || debit.IsNegative() || debit.GreaterThan(settlementRemaining(r)) {
		return 0, decimal.Zero, errors.New("TON settlement outside confirmed USD hold")
	}
	return billable, debit, nil
}

func (s *TONSettlements) post(ctx context.Context, tx sqlx.Session, r SolSettlement, state string, fee int64) error {
	prices, err := verifySettlementConsent(ctx, tx, r)
	if err != nil {
		return err
	}
	billable, debit, err := tonSettlementCharge(r, prices, state == SettlementSettled, fee)
	if err != nil {
		return err
	}
	source := account.Source{Type: account.BusinessMerchantTONFee, ID: r.TonIntentId.Int64, Action: account.ActionPost}
	if state == SettlementSettled {
		source = account.Source{Type: account.BusinessMerchantTONSettlement, ID: r.Id, Action: account.ActionPost}
	}
	voucher, err := s.svc.debitSettlement(ctx, tx, r, state, debit, source)
	if err != nil {
		return err
	}
	if _, err = tx.ExecCtx(ctx, "UPDATE merchant_ton_settlement_attempt SET merchant_nano=?,voucher_id=? WHERE intent_id=?", billable, voucher, r.TonIntentId.Int64); err != nil {
		return err
	}
	_, err = tx.ExecCtx(ctx, `UPDATE merchant_sol_settlement SET state=?,network_fee_nano=?,used_fee_nano=?,actual_gain_nano=?,actual_funding_nano=?,platform_storage_nano=?,
 charged_usd=charged_usd+?,closed_at=IF(?,UTC_TIMESTAMP(3),NULL) WHERE id=?`, state, r.NetworkFeeNano, r.UsedFeeNano+billable, r.ActualGainNano, r.ActualFundingNano, r.PlatformStorageNano, debit, state == SettlementSettled || state == SettlementFailed, r.Id)
	return err
}

func finishTONIntent(ctx context.Context, tx sqlx.Session, p *pm.ChainSendIntent, recovery, receipt string) error {
	res, err := tx.ExecCtx(ctx, `UPDATE chain_send_intent SET state=?,recovery_state=?,recovery_receipt_hash=?,recovery_lease_until=NULL,
 recovery_checked_at=UTC_TIMESTAMP(6),recovery_error='',last_error='',updated_at=UTC_TIMESTAMP(6)
 WHERE id=? AND body_hash=? AND state IN (?,?,?) AND recovery_state NOT IN (?,?)`, chainsend.Submitted, recovery, receipt, p.Id, p.BodyHash, chainsend.Signed, chainsend.BroadcastUnknown, chainsend.Submitted, chainsend.RecoveryFailed, chainsend.RecoveryConfirmed)
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil {
		return e
	} else if n != 1 {
		return chainsend.ErrConflict
	}
	return nil
}
