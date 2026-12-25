package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/paymentreview"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	SurplusReview       = "review"
	SurplusAuthorized   = "authorized"
	SurplusPayer        = "payer"
	SurplusPlatform     = "platform"
	SurplusReady        = "ready"
	SurplusPaying       = "paying"
	SurplusFeeReview    = "fee_review"
	SurplusReturned     = "returned"
	SurplusResidual     = "residual"
	actionReviewSurplus = "review_surplus"
)

type SolSurplusReturns struct {
	conn sqlx.SqlConn
	tx   *transaction.Runner
}

func (s *Service) SolSurplusReturns() *SolSurplusReturns {
	return &SolSurplusReturns{s.store.conn, s.tx}
}
func NewDevnetSurplusReturns(db *sql.DB) *SolSurplusReturns {
	return &SolSurplusReturns{sqlx.NewSqlConnFromDB(db), transaction.New(db)}
}

func (s *Service) surplusAssetEnabled(asset string) bool {
	return asset == chainassets.SolanaDevnetSOL || asset == chainassets.SolanaDevnetUSDC ||
		(asset != "" && asset == s.surplusTestUSDTAsset)
}

func (s *Service) unappliedRefundEnabled(asset, kind string) bool {
	switch kind {
	case chainreceipt.RefundUnderpaid:
		return s.localPaymentsEnabled && slices.Contains(s.shortRefundAssets, asset) &&
			(s.surplusAssetEnabled(asset) || chainassets.IsBaseWithdrawalAsset(asset) || chainassets.IsTONWithdrawalAsset(asset))
	case chainreceipt.RefundDuplicate, chainreceipt.RefundLate:
	default:
		return false
	}
	switch asset {
	case chainassets.SolanaDevnetSOL:
		return s.solUnappliedRefunds
	case chainassets.SolanaDevnetUSDC:
		return s.usdcUnappliedRefunds
	case chainassets.TONTestnetNative:
		return s.tonWholeRefunds
	case chainassets.TONDepositTestUSDT:
		return s.tonUSDTWholeRefunds
	case chainassets.BaseSepoliaETH:
		return s.baseETHWholeRefunds
	case baseusdc.AssetID:
		return s.baseUSDCWholeRefunds
	default:
		return asset != "" && asset == s.surplusTestUSDTAsset && s.usdtUnappliedRefunds
	}
}

func refundStatementLabels(kind string) (string, string) {
	if kind != "" {
		return kind, "Original receipt"
	}
	return "surplus", "Original excess"
}

type surplusSource struct {
	ReturnKind string `db:"return_kind"`
	Network    string `db:"network"`
	Kind       string `db:"event_kind"`
	Mint       string `db:"mint"`
	Program    string `db:"program_id"`
	Decimals   int    `db:"decimals"`
	Asset      string `db:"asset_id"`
	Event      int64  `db:"event_id"`
	Request    int64  `db:"request_id"`
	Signature  string `db:"signature"`
	Position   int64  `db:"instruction_index"`
	Wallet     string `db:"source_owner"`
	Collector  string `db:"recipient_owner"`
	Excess     string `db:"excess_atoms"`
	Principal  string `db:"principal"`
	Received   string `db:"amount_atoms"`
}

// Only a recorded split or a reserved whole receipt can be returned. Never
// accept a replacement wallet, mint or refund amount from the operator.
func readSurplusSource(ctx context.Context, tx sqlx.Session, event int64, lock bool) (surplusSource, error) {
	var r surplusSource
	q := `SELECT z.return_kind,x.network,e.event_kind,e.asset_id,e.mint,e.program_id,e.decimals,z.event_id,c.id request_id,x.signature,e.instruction_index,e.source_owner,e.recipient_owner,z.excess_atoms,c.amount_atoms principal,e.amount_atoms
 FROM chain_receipt_surplus z LEFT JOIN chain_receive_request original ON original.matched_event_id=z.split_event_id
 JOIN chain_receive_request c ON c.id=COALESCE(z.refund_request_id,original.id)
 JOIN chain_transfer_event e ON e.id=z.event_id JOIN chain_observed_transaction x ON x.id=e.transaction_id
 JOIN chain_receive_address a ON a.id=c.address_id AND a.owner=e.recipient_owner AND a.network=x.network
 WHERE z.event_id=?
 AND c.asset_id=e.asset_id AND c.payer_owner=e.source_owner AND c.purpose=?`
	if lock {
		q += " FOR UPDATE"
	}
	err := tx.QueryRowCtx(ctx, &r, q, event, chainreceipt.ReceiveMerchantPayment)
	if err != nil {
		return r, err
	}
	if r.ReturnKind != "" && r.Excess != r.Received {
		return r, chainreceipt.ErrReceiveMismatch
	}
	if r.Network == chainassets.BaseSepolia {
		native := r.Kind == chainreceipt.EVMValue && r.Position == 0 && r.Asset == chainassets.BaseSepoliaETH && r.Program == chainreceipt.EVMNativeProgram && r.Mint == "" && r.Decimals == 18
		token := r.Kind == chainreceipt.EVMLog && r.Position >= 0 && r.Asset == baseusdc.AssetID && strings.EqualFold(r.Mint, baseusdc.SepoliaContract) && r.Mint == r.Program && r.Decimals == 6
		if !native && !token {
			return r, chainreceipt.ErrReceiveMismatch
		}
		if r.ReturnKind != "" {
			return r, nil
		}
		excess, err := chainreceipt.MerchantExcess(&model.ChainReceiveRequest{Purpose: chainreceipt.ReceiveMerchantPayment, AmountAtoms: r.Principal}, r.Received)
		if err != nil || excess != r.Excess {
			return r, chainreceipt.ErrReceiveMismatch
		}
		return r, nil
	}
	if r.Network == chainassets.TONTestnet {
		native := r.Asset == chainassets.TONTestnetNative && r.Kind == chainreceipt.TONIncoming && r.Mint == "" && r.Program == chainreceipt.TONNativeProgram && r.Decimals == 9
		usdt := r.Asset == chainassets.TONDepositTestUSDT && r.Kind == chainreceipt.TONJetton && r.Mint == chainassets.TONDepositTestMaster && r.Program == r.Mint && r.Decimals == 6
		if r.Position != 0 || (!native && !usdt) {
			return r, chainreceipt.ErrReceiveMismatch
		}
	} else if r.Network != chainassets.SolanaDevnet || r.Kind != chainreceipt.SolanaInstruction ||
		(r.ReturnKind != "" && (r.Position < 0 || r.Position > 1)) {
		return r, chainreceipt.ErrReceiveMismatch
	} else if r.Asset == chainassets.SolanaDevnetSOL {
		if r.Mint != "" || r.Decimals != 9 || (r.ReturnKind != "" && (r.Position != 0 || r.Program != chainreceipt.SystemProgram)) {
			return r, chainreceipt.ErrReceiveMismatch
		}
	} else if mint, token := chainassets.SolanaTokenMint(r.Asset); !token || mint != r.Mint || r.Decimals != 6 || r.Program != chainreceipt.TokenProgram {
		return r, chainreceipt.ErrReceiveMismatch
	}
	if r.ReturnKind != "" {
		return r, nil
	}
	amount, e1 := strconv.ParseUint(r.Received, 10, 64)
	principal, e2 := strconv.ParseUint(r.Principal, 10, 64)
	if e1 != nil || e2 != nil || principal == 0 || principal >= amount || strconv.FormatUint(amount-principal, 10) != r.Excess {
		return r, chainreceipt.ErrReceiveMismatch
	}
	return r, nil
}

func readSurplusCase(ctx context.Context, tx sqlx.Session, event int64, lock bool) (r model.ChainSolSurplusReturn, err error) {
	q := "SELECT * FROM chain_sol_surplus_return WHERE event_id=?"
	if lock {
		q += " FOR UPDATE"
	}
	err = tx.QueryRowCtx(ctx, &r, q, event)
	return
}

func shortfallPending(state string) bool {
	return state == ShortfallAuthorized || state == ShortfallSubmitted || state == ShortfallFeeReview
}

// All three choices lock the receive request first. Only unsigned quotes
// can be retired when the operator selects a whole-receipt refund.
func excludeSupplement(ctx context.Context, tx sqlx.Session, request, event int64) error {
	var paired bool
	if err := tx.QueryRowCtx(ctx, &paired, `SELECT EXISTS(SELECT 1 FROM chain_receipt_supplement p
 WHERE p.request_id=? AND (p.first_event_id=? OR p.second_event_id=?)
 AND (p.confirmed_at IS NOT NULL OR `+supplementCurrent+`) FOR UPDATE)`, request, event, event); err != nil {
		return err
	}
	if paired {
		return chainreceipt.ErrReceiveConflict
	}
	var state string
	err := tx.QueryRowCtx(ctx, &state, `SELECT state FROM chain_receipt_shortfall
 WHERE request_id=? AND first_event_id=? ORDER BY id DESC LIMIT 1 FOR UPDATE`, request, event)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if shortfallPending(state) {
		return chainreceipt.ErrReceiveConflict
	}
	if state == ShortfallReady {
		_, err = tx.ExecCtx(ctx, `UPDATE chain_receipt_shortfall SET state=?,quote_json=NULL
 WHERE request_id=? AND first_event_id=? AND state=?`, ShortfallExpired, request, event, ShortfallReady)
	}
	return err
}

func (s *Service) ReviewSurplus(ctx context.Context, actor Actor, in ReceiptMatch, outgoing, fault string) error {
	if actor.Realm != Admin || !s.localPaymentsEnabled {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if !reasonOK(in.Reason) || in.Revision < 0 || in.Signature == "" || len(in.Signature) > 88 || len(outgoing) > 88 || (fault != SurplusPayer && fault != SurplusPlatform) {
		return apperror.New(apperror.InvalidArgument, nil)
	}
	event, err := s.Decode(TransferEventRealm, in.EventIdx)
	if err != nil {
		return apperror.New(apperror.InvalidArgument, err)
	}
	request, err := s.Decode(ReceiveRequestRealm, in.RequestIdx)
	if err != nil {
		return apperror.New(apperror.InvalidArgument, err)
	}
	target := &Account{Id: event}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := s.check(ctx, m, actor, true, true); e != nil {
			return e
		}
		if in.ReturnKind != "" {
			q, e := lockReceiveRequest(ctx, tx, request)
			if e != nil {
				return e
			}
			if in.ReturnKind == chainreceipt.RefundUnderpaid {
				if e = excludeSupplement(ctx, tx, request, event); e != nil {
					return e
				}
			}
			if e = chainreceipt.ReserveUnappliedRefund(ctx, tx, q, event, in.ReturnKind); e != nil {
				return e
			}
		}
		origin, e := readSurplusSource(ctx, tx, event, true)
		if e != nil {
			return e
		}
		if origin.Request != request || origin.Signature != in.Signature || origin.ReturnKind != in.ReturnKind {
			return chainreceipt.ErrReceiveConflict
		}
		if e = checkReceiptRevision(ctx, tx, event, in.Signature, in.Revision); e != nil {
			return e
		}
		if origin.Network == chainassets.BaseSepolia || origin.Network == chainassets.TONTestnet {
			review := reviewBaseSurplus
			if origin.Network == chainassets.TONTestnet {
				review = reviewTONSurplus
			}
			before, after, e := review(ctx, tx, origin, outgoing, fault)
			if e != nil || before == "" {
				return e
			}
			return s.audit(ctx, m, actor, actionReviewSurplus, TransferEventRealm, target, before, after, in.Reason, ResultSuccess)
		}
		r, e := readSurplusCase(ctx, tx, event, true)
		before := fmt.Sprintf("%s %d excess %s v%d", origin.Signature, origin.Position, origin.Excess, in.Revision)
		after := fmt.Sprintf("%s %s", in.RequestIdx, fault)
		if origin.ReturnKind != "" {
			before = fmt.Sprintf("%s %d %s full %s v%d", origin.Signature, origin.Position, origin.ReturnKind, origin.Excess, in.Revision)
		}
		if outgoing == "" {
			if e == nil {
				if r.Responsibility == fault {
					return nil
				}
				return chainreceipt.ErrReceiveConflict
			}
			if !errors.Is(e, sql.ErrNoRows) {
				return e
			}
			if !s.surplusAssetEnabled(origin.Asset) {
				return chainreceipt.ErrReceiveMismatch
			}
			_, e = tx.ExecCtx(ctx, `INSERT INTO chain_sol_surplus_return(event_id,responsibility,state,pending_atoms,asset_id) VALUES(?,?,?,?,?)`, event, fault, SurplusReady, origin.Excess, origin.Asset)
		} else {
			if e != nil {
				return e
			}
			var a model.ChainSolSurplusAttempt
			e = tx.QueryRowCtx(ctx, &a, `SELECT a.* FROM chain_sol_surplus_attempt a JOIN solana_payout p ON p.id=a.payout_id
            WHERE a.event_id=? AND p.signature=? AND p.state=? AND a.failure_json IS NOT NULL FOR UPDATE`, event, outgoing, chainsend.SolanaFailed)
			if e != nil {
				return e
			}
			if a.FeeBearer == fault {
				return nil
			}
			if r.State != SurplusFeeReview || r.PayoutId.Int64 != a.PayoutId || !a.NetworkFee.Valid || a.FeeBearer != "" || r.PendingAtoms != a.GrossAtoms || r.ChargedAtoms != a.PriorCharge || (fault == SurplusPayer && r.Responsibility != SurplusPayer) {
				return chainreceipt.ErrReceiveConflict
			}
			charge, err := surplusCharge(a, origin.Asset, fault, a.NetworkFee.Int64, 0)
			if err != nil {
				return err
			}
			pending, err := remainingAtoms(r.PendingAtoms, 0, charge)
			if err != nil || pending == "0" {
				return chainsend.ErrSolanaIntent
			}
			if _, e = tx.ExecCtx(ctx, "UPDATE chain_sol_surplus_attempt SET fee_bearer=? WHERE payout_id=?", fault, a.PayoutId); e != nil {
				return e
			}
			_, e = tx.ExecCtx(ctx, "UPDATE chain_sol_surplus_return SET state=?,pending_atoms=?,charged_atoms=charged_atoms+? WHERE event_id=?", SurplusReady, pending, charge, event)
			before += " failed " + outgoing
			after += fmt.Sprintf(" fee %d charged %d pending %s", a.NetworkFee.Int64, charge, pending)
		}
		if e != nil {
			return e
		}
		return s.audit(ctx, m, actor, actionReviewSurplus, TransferEventRealm, target, before, after, in.Reason, ResultSuccess)
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || errors.Is(err, chainreceipt.ErrReceiveConflict) || errors.Is(err, chainreceipt.ErrReceiveMismatch) {
			err = apperror.New(apperror.Conflict, err)
		}
		return s.failure(ctx, actor, actionReviewSurplus, TransferEventRealm, target, in.Reason, err)
	}
	return nil
}

func receiptRevision(ctx context.Context, tx sqlx.Session, event int64, signature string) (int64, error) {
	return evidenceRevision(ctx, tx, paymentreview.Receipt, event, signature)
}

func evidenceRevision(ctx context.Context, tx sqlx.Session, kind string, id int64, signature string) (int64, error) {
	var revision int64
	err := tx.QueryRowCtx(ctx, &revision, `SELECT revision FROM merchant_sol_evidence_review WHERE attempt_kind=? AND source_id=? AND signature=? ORDER BY revision DESC LIMIT 1 FOR UPDATE`, kind, id, signature)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	return revision, nil
}

func checkReceiptRevision(ctx context.Context, tx sqlx.Session, event int64, signature string, want int64) error {
	revision, err := receiptRevision(ctx, tx, event, signature)
	if err != nil {
		return err
	}
	if revision != want {
		return apperror.New(apperror.Conflict, paymentreview.ErrRevision)
	}
	return nil
}

func remainingAtoms(gross string, sent uint64, charge int64) (string, error) {
	amount, err := strconv.ParseUint(gross, 10, 64)
	if err != nil || sent > amount || charge < 0 || uint64(charge) > amount-sent {
		return "", chainsend.ErrSolanaIntent
	}
	return strconv.FormatUint(amount-sent-uint64(charge), 10), nil
}
