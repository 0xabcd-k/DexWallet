package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/paymentreview"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	ReceiveRequestRealm   Realm = "receive_request"
	ExceptionReceipts           = paymentreview.Receipt
	ExceptionCredits            = paymentreview.CreditScope
	ExceptionPayouts            = "payout"
	actionAssignException       = "assign_exception"

	IssuePendingPayout = "pending_payout"
	IssueNoRequest     = "no_request"
	IssueEvidence      = "invalid_evidence"
	IssuePlatform      = "platform_source"
	IssueDuplicate     = chainreceipt.RefundDuplicate
	IssueSender        = "wrong_sender"
	IssueAsset         = "wrong_asset"
	IssueUnder         = chainreceipt.RefundUnderpaid
	IssueOver          = "overpaid"
	IssueSurplus       = "excess_pending"
	IssueEarly         = "early"
	IssueLate          = chainreceipt.RefundLate
	IssueUnmatched     = "unmatched"
)

var exceptionRealms = map[string]Realm{
	paymentreview.SolCredit: SolCreditRealm,
	paymentreview.Receipt:   TransferEventRealm, paymentreview.Withdrawal: Withdrawal,
	paymentreview.SolPayout: SolRefundRealm, paymentreview.BasePayout: BaseRefundRealm,
	paymentreview.TONPayout: TONRefundRealm, paymentreview.Settlement: SolSettlementRealm,
}

type AdminException struct {
	Kind            string       `db:"kind"`
	SourceID        int64        `db:"source_id"`
	Signature       string       `db:"signature"`
	CreatedAt       time.Time    `db:"created_at"`
	Asset           string       `db:"asset"`
	Recipient       string       `db:"recipient"`
	Revision        int64        `db:"revision"`
	Operator        string       `db:"operator_name"`
	Owner           string       `db:"owner_name"`
	MissingEvidence string       `db:"missing_evidence"`
	NextCheck       sql.NullTime `db:"next_check_at"`
	Priority        time.Time    `db:"priority_at"`

	DepositOrderIdx, PayerIdx                        string   `db:"-"`
	USDPerCoin, GasUSDPerCoin, GasUSD, FeeSol        string   `db:"-"`
	CanCredit                                        bool     `db:"-"`
	RequestIdx, LiabilityQuantity                    string   `db:"-"`
	AllocatedQuantity, ExcessQuantity                string   `db:"-"`
	ReturnState                                      string   `db:"return_state"`
	ReturnResponsibility                             string   `db:"return_responsibility"`
	ReturnSignature                                  string   `db:"return_signature"`
	ReturnFee, ReturnCharged, ReturnFunding          string   `db:"-"`
	ReturnKind                                       string   `db:"-"`
	CanReviewReturn                                  bool     `db:"-"`
	ReceiptMint, ShortQuantity, SupplementPartnerIdx string   `db:"-"`
	ShortfallIdx                                     string   `db:"shortfall_idx"`
	ShortfallState                                   string   `db:"shortfall_state"`
	ShortfallSignature                               string   `db:"shortfall_signature"`
	ShortfallRevision                                int64    `db:"shortfall_revision"`
	CanReviewShortfall                               bool     `db:"-"`
	CanPrepareSupplement                             bool     `db:"-"`
	CanAllocate, CanMatch                            bool     `db:"-"`
	Idx, UserIdx, MerchantIdx                        string   `db:"-"`
	Issues                                           []string `db:"-"`
	OrderNo, AmountUSD, Quantity                     string   `db:"-"`
	Network, Sender, EventKind                       string   `db:"-"`
	Position, Slot, IncludedAt, OpensAt, ExpiresAt   int64    `db:"-"`
	ExpectedSender, ExpectedAsset, ExpectedAtoms     string   `db:"-"`
	ExpectedQuantity, MatchedEventIdx                string   `db:"-"`
}

type ExceptionSnapshot struct {
	AsOf        time.Time
	Liabilities []chainreceipt.ReceiptLiability
}

func (s *Service) AdminExceptions(ctx context.Context, actor Actor, scope string, page int64, dueOnly bool) ([]AdminException, bool, ExceptionSnapshot, error) {
	return s.AdminExceptionsByEvent(ctx, actor, scope, page, dueOnly, "")
}

func (s *Service) AdminExceptionsByEvent(ctx context.Context, actor Actor, scope string, page int64, dueOnly bool, eventIdx string) ([]AdminException, bool, ExceptionSnapshot, error) {
	snapshot := ExceptionSnapshot{AsOf: time.Now().UTC().Truncate(time.Millisecond)}
	if actor.Realm != Admin {
		return nil, false, snapshot, apperror.New(apperror.PermissionDenied, nil)
	}
	if _, err := s.check(ctx, s.store, actor, true, false); err != nil {
		return nil, false, snapshot, err
	}
	if page < 1 || page > 1000000 || (scope != ExceptionReceipts && scope != ExceptionPayouts && scope != ExceptionCredits) {
		return nil, false, snapshot, apperror.New(apperror.InvalidArgument, nil)
	}
	var args []any
	if dueOnly {
		args = append(args, snapshot.AsOf)
	}
	if eventIdx != "" {
		id, err := s.Decode(TransferEventRealm, eventIdx)
		if err != nil || id <= 0 || scope != ExceptionReceipts {
			return nil, false, snapshot, apperror.New(apperror.InvalidArgument, err)
		}
		args = append(args, id)
	}
	args = append(args, PageSize+1, (page-1)*PageSize)
	query := "WITH visible AS (" + paymentreview.ExceptionPageSQL(scope, dueOnly, eventIdx != "") + ") "
	var items []AdminException
	var err error
	if scope == ExceptionCredits {
		items, err = s.pendingCredits(ctx, query, args)
	} else if scope == ExceptionPayouts {
		items, err = s.pendingPayouts(ctx, query, args)
	} else {
		err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
			var e error
			items, e = s.unmatchedReceipts(ctx, tx, query, args)
			if e != nil {
				return e
			}
			snapshot.Liabilities, e = chainreceipt.PendingLiabilities(ctx, tx)
			return e
		})
	}
	if err != nil {
		return nil, false, snapshot, err
	}
	more := len(items) > PageSize
	if more {
		items = items[:PageSize]
	}
	for i := range items {
		r := &items[i]
		if r.Idx, err = s.Idx(exceptionRealms[r.Kind], r.SourceID); err != nil {
			return nil, false, snapshot, err
		}
	}
	return items, more, snapshot, nil
}

func (s *Service) AssignException(ctx context.Context, actor Actor, kind, idx, signature string, revision int64, in paymentreview.Assignment) error {
	if actor.Realm != Admin {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	realm, ok := exceptionRealms[kind]
	if !ok {
		return apperror.New(apperror.InvalidArgument, nil)
	}
	id, err := s.Decode(realm, idx)
	if err != nil {
		return apperror.New(apperror.InvalidArgument, err)
	}
	key := paymentreview.Key{Kind: kind, SourceID: id, Signature: signature}
	return s.assignEvidence(ctx, actor, actionAssignException, realm, id, key, signature, revision, in)
}

const payoutDetails = `SELECT v.*,COALESCE(w.user_id,0) user_id,COALESCE(o.merchant_id,s.merchant_id,0) merchant_id,
 COALESCE(o.order_no,'') order_no,COALESCE(w.total_usd,o.amount_usd,s.amount_usd) amount,
 COALESCE(w.recipient,l.recipient,b.recipient,t.recipient,s.recipient) recipient,
 COALESCE(w.asset_id,l.asset_id,b.asset_id,s.asset_id,IF(t.principal_usdt_atoms>0,?,?)) asset
 FROM visible v
 LEFT JOIN usd_withdrawal w ON v.kind='withdrawal' AND w.id=v.source_id
 LEFT JOIN merchant_sol_refund l ON v.kind='out_sol' AND l.id=v.source_id
 LEFT JOIN merchant_base_refund b ON v.kind='out_base' AND b.id=v.source_id
 LEFT JOIN merchant_ton_refund t ON v.kind='out_ton' AND t.id=v.source_id
 LEFT JOIN merchant_order o ON o.id=COALESCE(l.order_id,b.order_id,t.order_id)
 LEFT JOIN merchant_sol_settlement s ON v.kind='settlement' AND s.id=v.source_id
 ORDER BY v.priority_at,v.kind,v.source_id`

func (s *Service) pendingPayouts(ctx context.Context, query string, args []any) ([]AdminException, error) {
	var rows []struct {
		AdminException
		UserID     int64           `db:"user_id"`
		MerchantID int64           `db:"merchant_id"`
		Number     string          `db:"order_no"`
		Amount     decimal.Decimal `db:"amount"`
	}
	args = append(args, chainassets.TONDepositTestUSDT, chainassets.TONTestnetNative)
	if err := s.store.conn.QueryRowsCtx(ctx, &rows, query+payoutDetails, args...); err != nil {
		return nil, err
	}
	out := make([]AdminException, 0, len(rows))
	for _, r := range rows {
		var err error
		if r.UserIdx, err = s.Idx(Product, r.UserID); err != nil {
			return nil, err
		}
		if r.MerchantIdx, err = s.Idx(MerchantProfile, r.MerchantID); err != nil {
			return nil, err
		}
		r.OrderNo, r.AmountUSD = r.Number, r.Amount.StringFixed(2)
		r.Issues = []string{IssuePendingPayout}
		out = append(out, r.AdminException)
	}
	return out, nil
}

const receiptDetails = `SELECT v.*,a.id address_id,a.route,x.network,x.slot,x.evidence_json,e.event_kind,e.instruction_index,x.fee_payer,
 COALESCE(h.attempt_idx,'') shortfall_idx,COALESCE(h.state,'') shortfall_state,COALESCE(h.tx_signature,'') shortfall_signature,COALESCE(h.first_revision,0) shortfall_revision,
 e.program_id,e.mint,e.source_account,e.recipient_account,
 IF(p.first_event_id=e.id,p.second_event_id,p.first_event_id) partner_event_id,
 e.source_owner,e.recipient_owner recipient,e.asset_id asset,e.decimals,e.amount_atoms,src.id IS NOT NULL platform_source, z.excess_atoms, COALESCE(z.return_kind,'') reserved_kind,
 COALESCE(sur.pending_atoms,bsur.pending_atoms,CAST(tsur.pending_atoms AS CHAR),z.excess_atoms,'') pending_atoms, COALESCE(sur.state,bsur.state,tsur.state,'') return_state,
 COALESCE(sur.responsibility,bsur.responsibility,tsur.responsibility,'') return_responsibility, COALESCE(sp.signature,bp.tx_hash,tp.body_hash,'') return_signature,
 COALESCE(CAST(sa.network_fee AS CHAR),ba.actual_wei,CAST(ta.actual_nano AS CHAR)) network_fee, COALESCE(sp.ata_funding_lamports,ta.funding_nano) ata_funding_lamports,
 COALESCE(CAST(sur.charged_atoms AS CHAR),bsur.charged_atoms,CAST(tsur.charged_atoms AS CHAR)) charged_atoms,COALESCE(sc.valid_until,bc.valid_until,tc.valid_until) consent_until
 FROM visible v JOIN chain_transfer_event e ON e.id=v.source_id
 LEFT JOIN chain_receipt_shortfall h ON h.id=(SELECT MAX(sh.id) FROM chain_receipt_shortfall sh WHERE sh.first_event_id=e.id)
 JOIN chain_observed_transaction x ON x.id=e.transaction_id
 JOIN chain_receive_address a ON a.network=x.network AND a.owner=e.recipient_owner
 LEFT JOIN chain_receive_address src ON src.network=x.network AND src.owner=e.source_owner
 LEFT JOIN chain_receipt_surplus z ON z.event_id=e.id
 LEFT JOIN chain_receipt_supplement p ON (p.first_event_id=e.id OR p.second_event_id=e.id) AND p.confirmed_at IS NULL AND ` + supplementCurrent + `
 LEFT JOIN chain_ton_surplus_return tsur ON tsur.event_id=e.id
  LEFT JOIN chain_base_surplus_return bsur ON bsur.event_id=e.id
 LEFT JOIN chain_send_intent tp ON tp.id=tsur.intent_id
 LEFT JOIN chain_ton_surplus_attempt ta ON ta.intent_id=tp.id
 LEFT JOIN chain_ton_surplus_attempt tc ON tc.event_id=e.id AND tc.previous_id=COALESCE(tsur.intent_id,0) AND tc.wallet_signature<>'' AND tc.intent_id IS NULL
 LEFT JOIN base_payout bp ON bp.id=bsur.payout_id
 LEFT JOIN chain_base_surplus_attempt ba ON ba.payout_id=bp.id
 LEFT JOIN chain_base_surplus_attempt bc ON bc.event_id=e.id AND bc.previous_id=COALESCE(bsur.payout_id,0) AND bc.wallet_signature<>'' AND bc.payout_id IS NULL
 LEFT JOIN chain_sol_surplus_return sur ON sur.event_id=e.id
 LEFT JOIN chain_sol_surplus_consent sc ON sc.event_id=sur.event_id AND sc.previous_id=COALESCE(sur.payout_id,0) AND sc.accepted_at IS NOT NULL
 LEFT JOIN solana_payout sp ON sp.id=sur.payout_id
 LEFT JOIN chain_sol_surplus_attempt sa ON sa.payout_id=sur.payout_id
 ORDER BY v.priority_at,v.source_id`

type receiptRow struct {
	ReservedKind     string        `db:"reserved_kind"`
	Program          string        `db:"program_id"`
	Mint             string        `db:"mint"`
	SourceAccount    string        `db:"source_account"`
	RecipientAccount string        `db:"recipient_account"`
	Partner          sql.NullInt64 `db:"partner_event_id"`
	FeePayer         string        `db:"fee_payer"`
	Funding          sql.NullInt64 `db:"ata_funding_lamports"`
	AdminException
	ConsentUntil sql.NullInt64  `db:"consent_until"`
	Address      int64          `db:"address_id"`
	Route        string         `db:"route"`
	Chain        string         `db:"network"`
	Height       int64          `db:"slot"`
	Evidence     string         `db:"evidence_json"`
	Event        string         `db:"event_kind"`
	Index        int64          `db:"instruction_index"`
	Source       string         `db:"source_owner"`
	Places       int32          `db:"decimals"`
	Atoms        string         `db:"amount_atoms"`
	Platform     bool           `db:"platform_source"`
	Surplus      sql.NullString `db:"excess_atoms"`
	Pending      string         `db:"pending_atoms"`
	Fee          sql.NullString `db:"network_fee"`
	Charged      sql.NullString `db:"charged_atoms"`
}

type receiveRoute struct {
	address   int64
	reference string
}

// Reuse the attribution parser. In particular a shared TON address without
// its verified reference must never fall back to a similar amount or sender.
func (s *Service) unmatchedReceipts(ctx context.Context, tx sqlx.Session, query string, args []any) ([]AdminException, error) {
	var rows []receiptRow
	if err := tx.QueryRowsCtx(ctx, &rows, query+receiptDetails, args...); err != nil {
		return nil, err
	}
	keys := make([]receiveRoute, len(rows))
	var terms []any
	for i := range rows {
		r := &rows[i]
		r.Network, r.Slot, r.Sender, r.EventKind, r.Position = r.Chain, r.Height, r.Source, r.Event, r.Index
		if (r.Chain == chainassets.SolanaDevnet && r.Program == chainreceipt.TokenProgram) || (r.Chain == chainassets.BaseSepolia && r.Asset == baseusdc.AssetID) || (r.Chain == chainassets.TONTestnet && r.Asset == chainassets.TONDepositTestUSDT) {
			r.ReceiptMint = r.Mint
		}
		var err error
		if r.Quantity, err = receiptQuantity(r.Atoms, r.Places); err != nil {
			return nil, err
		}
		if r.Surplus.Valid {
			r.LiabilityQuantity, err = receiptQuantity(r.Pending, r.Places)
			if err != nil {
				return nil, err
			}
			r.ExcessQuantity, err = receiptQuantity(r.Surplus.String, r.Places)
			if err != nil {
				return nil, err
			}
			if r.Fee.Valid {
				gasPlaces := int32(9)
				if r.Chain == chainassets.BaseSepolia {
					gasPlaces = 18
				}
				r.ReturnFee, err = receiptQuantity(r.Fee.String, gasPlaces)
				if err != nil {
					return nil, err
				}
				if r.Funding.Int64 > 0 {
					r.ReturnFunding = decimal.New(r.Funding.Int64, -9).String()
				}
			}
			if r.Charged.Valid {
				r.ReturnCharged, err = receiptQuantity(r.Charged.String, r.Places)
				if err != nil {
					return nil, err
				}
			}
			if r.ReservedKind == "" {
				r.Issues = append(r.Issues, IssueSurplus)
			}
		} else if r.Platform {
			r.Issues = append(r.Issues, IssuePlatform)
		} else {
			r.LiabilityQuantity = r.Quantity
		}
		k := chainreceipt.EventKey{Network: r.Chain, Kind: r.Event, Signature: r.Signature, Index: int(r.Index)}
		when, ref, err := chainreceipt.ReceiveEvidence(k, r.Evidence, r.Route)
		r.IncludedAt = when * 1000
		switch {
		case errors.Is(err, chainreceipt.ErrNoReceiveRequest):
			r.Issues = append(r.Issues, IssueNoRequest)
		case err != nil:
			r.Issues = append(r.Issues, IssueEvidence)
		default:
			keys[i] = receiveRoute{r.Address, ref}
			terms = append(terms, r.Address, ref)
		}
	}
	requests := map[receiveRoute]*model.ChainReceiveRequest{}
	if len(terms) > 0 {
		var found []model.ChainReceiveRequest
		placeholders := strings.Repeat("(?,?),", len(terms)/2)
		if err := tx.QueryRowsCtx(ctx, &found, "SELECT * FROM chain_receive_request WHERE (address_id,payment_reference) IN ("+strings.TrimSuffix(placeholders, ",")+")", terms...); err != nil {
			return nil, err
		}
		for i := range found {
			q := &found[i]
			requests[receiveRoute{q.AddressId, q.PaymentReference}] = q
		}
	}
	out := make([]AdminException, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		if keys[i].address != 0 {
			if err := s.compareReceipt(r, requests[keys[i]]); err != nil {
				return nil, err
			}
		}
		out = append(out, r.AdminException)
	}
	return out, nil
}

func (r *receiptRow) eventFacts() chainreceipt.Event {
	return chainreceipt.Event{
		Kind: r.Event, Instruction: int(r.Index), AssetID: r.Asset, ProgramID: r.Program, Mint: r.Mint, Decimals: int(r.Places),
		SourceOwner: r.Source, SourceAccount: r.SourceAccount, RecipientOwner: r.Recipient, RecipientAccount: r.RecipientAccount, Atoms: r.Atoms,
	}
}

func (s *Service) compareReceipt(r *receiptRow, q *model.ChainReceiveRequest) error {
	if q == nil {
		r.Issues = append(r.Issues, IssueNoRequest)
		return nil
	}
	var err error
	if r.RequestIdx, err = s.Idx(ReceiveRequestRealm, q.Id); err != nil {
		return err
	}
	if q.Purpose == chainreceipt.ReceiveMerchantPayment {
		r.MerchantIdx, err = s.Idx(MerchantProfile, q.BeneficiaryId)
	} else {
		r.UserIdx, err = s.Idx(Product, q.BeneficiaryId)
	}
	if err != nil {
		return err
	}
	r.ExpectedAsset, r.ExpectedAtoms, r.ExpectedSender = q.AssetId, q.AmountAtoms, q.PayerOwner
	r.OpensAt, r.ExpiresAt = q.OpensAt*1000, q.ExpiresAt*1000
	if q.MatchedEventId.Valid && q.MatchedEventId.Int64 != r.SourceID {
		r.Issues = append(r.Issues, IssueDuplicate)
		if r.MatchedEventIdx, err = s.Idx(TransferEventRealm, q.MatchedEventId.Int64); err != nil {
			return err
		}
	}
	if r.Sender != r.ExpectedSender {
		r.Issues = append(r.Issues, IssueSender)
	}
	if r.Asset != q.AssetId {
		r.Issues = append(r.Issues, IssueAsset)
	} else {
		if r.ExpectedQuantity, err = receiptQuantity(q.AmountAtoms, r.Places); err != nil {
			return err
		}
		// Both values are canonical unsigned integers, including 256-bit amounts.
		switch {
		case r.Surplus.Valid && r.ReservedKind == "":
			excess, err := chainreceipt.MerchantExcess(q, r.Atoms)
			if err != nil || excess != r.Surplus.String || !q.MatchedEventId.Valid || q.MatchedEventId.Int64 != r.SourceID {
				return chainreceipt.ErrReceiveMismatch
			}
			r.AllocatedQuantity = r.ExpectedQuantity
			if r.ReturnState == SurplusReady && r.ConsentUntil.Int64 > time.Now().Unix() {
				r.ReturnState = SurplusAuthorized
			}
			sol := r.Chain == chainassets.SolanaDevnet && (s.surplusAssetEnabled(r.Asset) || r.ReturnState == SurplusFeeReview) && r.Event == chainreceipt.SolanaInstruction
			base := r.Chain == chainassets.BaseSepolia && ((r.Asset == chainassets.BaseSepoliaETH && r.Event == chainreceipt.EVMValue && r.Index == 0) || (r.Asset == baseusdc.AssetID && r.Event == chainreceipt.EVMLog))
			ton := r.Chain == chainassets.TONTestnet && r.Index == 0 && ((r.Asset == chainassets.TONTestnetNative && r.Event == chainreceipt.TONIncoming) || (r.Asset == chainassets.TONDepositTestUSDT && r.Event == chainreceipt.TONJetton))
			r.CanReviewReturn = s.localPaymentsEnabled && (sol || base || ton) && !r.Platform && (r.ReturnState == "" || r.ReturnState == SurplusFeeReview)
		case len(r.Atoms) < len(q.AmountAtoms) || len(r.Atoms) == len(q.AmountAtoms) && r.Atoms < q.AmountAtoms:
			r.Issues = append(r.Issues, IssueUnder)
		case r.Atoms != q.AmountAtoms:
			r.Issues = append(r.Issues, IssueOver)
		}
	}
	if r.IncludedAt < r.OpensAt {
		r.Issues = append(r.Issues, IssueEarly)
	}
	if r.IncludedAt >= r.ExpiresAt {
		r.Issues = append(r.Issues, IssueLate)
	}
	underpaid := len(r.Issues) == 1 && r.Issues[0] == IssueUnder && q.Purpose == chainreceipt.ReceiveMerchantPayment
	if !r.Platform && !r.Partner.Valid && !shortfallPending(r.ShortfallState) && (underpaid || r.IncludedAt >= r.ExpiresAt || q.MatchedEventId.Valid) {
		r.ReturnKind = chainreceipt.UnappliedKind(r.Chain, q, r.SourceID, r.Route, r.FeePayer, r.Signature, r.Height, r.Evidence, r.eventFacts())
		if r.ReturnKind != "" && (r.ReservedKind == "" || (r.ReservedKind == r.ReturnKind && r.Surplus.String == r.Atoms)) {
			if r.ReturnState == SurplusReady && r.ConsentUntil.Int64 > time.Now().Unix() {
				r.ReturnState = SurplusAuthorized
			}
			supported := r.Chain == chainassets.BaseSepolia || r.Chain == chainassets.TONTestnet || s.surplusAssetEnabled(r.Asset)
			r.CanReviewReturn = s.localPaymentsEnabled && ((r.ReturnState == "" && supported) || r.ReturnState == SurplusFeeReview)
		}
	}
	if underpaid {
		short, err := chainreceipt.MerchantShortfall(q, r.Atoms)
		if err != nil {
			return err
		}
		if r.ShortQuantity, err = receiptQuantity(short, r.Places); err != nil {
			return err
		}
		if r.Partner.Valid {
			if r.SupplementPartnerIdx, err = s.Idx(TransferEventRealm, r.Partner.Int64); err != nil {
				return err
			}
		}
		r.CanPrepareSupplement = s.localPaymentsEnabled && !r.Surplus.Valid && !r.Partner.Valid &&
			s.supplementEnabled(r.Chain, r.Asset) &&
			chainreceipt.SupplementEligible(r.Chain, r.Route, r.FeePayer, q, r.Signature, r.Height, r.Evidence, r.eventFacts())
	}
	if (r.Chain == chainassets.SolanaDevnet || r.Chain == chainassets.BaseSepolia || r.Chain == chainassets.TONTestnet) && s.localPaymentsEnabled {
		if r.ShortfallState == ShortfallSubmitted || r.ShortfallState == ShortfallFeeReview {
			r.CanPrepareSupplement = false
		}
		r.CanReviewShortfall = r.ShortfallState == ShortfallFeeReview
		if r.CanPrepareSupplement && r.ExpiresAt > time.Now().UnixMilli() && (r.ShortfallIdx == "" || r.ShortfallState == ShortfallExpired || r.ShortfallState == ShortfallFailed || r.ShortfallState == ShortfallReady && r.ShortfallRevision != r.Revision) {
			r.CanReviewShortfall = chainreceipt.DirectShortfallReceipt(q, r.Signature, r.Height, r.Evidence, r.eventFacts())
		}
	}
	if len(r.Issues) == 1 && r.Issues[0] == IssueOver && q.Purpose == chainreceipt.ReceiveMerchantPayment {
		excess, err := chainreceipt.MerchantExcess(q, r.Atoms)
		if err != nil {
			return err
		}
		if r.ExcessQuantity, err = receiptQuantity(excess, r.Places); err != nil {
			return err
		}
		r.CanAllocate = true
	}
	if len(r.Issues) == 0 {
		r.Issues = []string{IssueUnmatched}
		r.CanMatch = true
	}
	return nil
}
