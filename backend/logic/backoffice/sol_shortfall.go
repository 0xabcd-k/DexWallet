package backoffice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	actionReviewShortfall     = "review_sol_shortfall"
	actionReviewTONShortfall  = "review_ton_shortfall"
	actionReviewBaseShortfall = "review_base_shortfall"
	ShortfallReady            = "ready"
	ShortfallAuthorized       = "authorized"
	ShortfallSubmitted        = "submitted"
	ShortfallFeeReview        = "fee_review"
	ShortfallFailed           = "failed"
	ShortfallExpired          = "expired"
	ShortfallUnapplied        = "unapplied"
)

type Shortfall struct {
	Memo, ReceiveHash                                                      string
	TON                                                                    *chainassets.TONShortfallPrice
	FeeCapWei, ETHUSD, AssetUSD, Digest                                    string
	QuotedAt, ValidBefore                                                  int64
	AttemptIdx, RequestIdx, MerchantIdx, Wallet, Collector, FirstSignature string
	TotalLamports, FirstLamports, DueLamports                              string
	AssetID, Mint, TotalAtoms, FirstAtoms, DueAtoms, TokenUSD              string
	FirstInstruction                                                       int64
	ExpiresAt                                                              int64
	Responsibility, State, PriorUSD, ChargedUSD, TxSignature               string
	AccountIdx, Sponsor, Blockhash, FeeLamports, FeeUSD, SOLUSD            string
	ValidUntil                                                             int64
	ExecutionEnabled                                                       bool
}

func (s *Service) shortfallEnabled(asset string) bool {
	switch asset {
	case chainassets.TONTestnetNative:
		return s.tonShortfalls
	case chainassets.TONDepositTestUSDT:
		return s.tonUSDTShortfalls
	case chainassets.BaseSepoliaETH:
		return s.baseETHShortfalls
	case baseusdc.AssetID:
		return s.baseUSDCShortfalls
	case chainassets.SolanaDevnetSOL:
		return s.solShortfalls
	case chainassets.SolanaDevnetUSDC:
		return s.usdcShortfalls
	default:
		return asset != "" && asset == s.surplusTestUSDTAsset && s.usdtShortfalls
	}
}

// Existing native statements and persisted authorizations predate assetId.
func shortfallAsset(asset string) string {
	if asset == "" {
		return chainassets.SolanaDevnetSOL
	}
	return asset
}

func ShortfallInquiry(idx, wallet, asset string, until int64) string {
	return fmt.Sprintf("%s\nAccount: %s\nWallet: %s\nRead shortfalls and get quotes only. No payment or fee authorization.\nValid until (Unix): %d", supplementHeader(asset, "shortfall inquiry"), idx, wallet, until)
}

func (v Shortfall) quantities() (total, paid, due string) {
	if shortfallAsset(v.AssetID) == chainassets.SolanaDevnetSOL {
		return v.TotalLamports, v.FirstLamports, v.DueLamports
	}
	return v.TotalAtoms, v.FirstAtoms, v.DueAtoms
}

func (v Shortfall) transfer() (chainassets.SolShortfallTransfer, error) {
	_, _, due := v.quantities()
	atoms, e := strconv.ParseUint(due, 10, 64)
	if e != nil || atoms == 0 || strconv.FormatUint(atoms, 10) != due {
		return chainassets.SolShortfallTransfer{}, chainreceipt.ErrReceiveMismatch
	}
	return chainassets.SolShortfallTransfer{AssetID: shortfallAsset(v.AssetID), Wallet: v.Wallet, Collector: v.Collector, Atoms: atoms}, nil
}

func (v Shortfall) amounts() (principal decimal.Decimal, fee int64, usd decimal.Decimal, err error) {
	if chainassets.IsTONWithdrawalAsset(v.AssetID) {
		principal, usd, err = v.tonAmounts()
		return
	}
	if chainassets.IsBaseWithdrawalAsset(v.AssetID) {
		principal, usd, err = v.baseAmounts()
		return
	}
	total, first, due := v.quantities()
	amount, e1 := decimal.NewFromString(due)
	fee, e2 := strconv.ParseInt(v.FeeLamports, 10, 64)
	price, e3 := decimal.NewFromString(v.SOLUSD)
	if e1 != nil || e2 != nil || e3 != nil || !price.IsPositive() || fee <= 0 || !amount.IsPositive() || v.ValidUntil > v.ExpiresAt {
		return decimal.Zero, 0, decimal.Zero, chainreceipt.ErrReceiveMismatch
	}
	if shortfallAsset(v.AssetID) == chainassets.SolanaDevnetSOL {
		if v.Mint != "" || v.TokenUSD != "" || v.FirstInstruction != 0 || v.TotalAtoms != "" || v.FirstAtoms != "" || v.DueAtoms != "" {
			return decimal.Zero, 0, decimal.Zero, chainreceipt.ErrReceiveMismatch
		}
		principal = amount.Shift(-9).Mul(price)
	} else {
		mint, ok := chainassets.SolanaTokenMint(v.AssetID)
		rate, e := decimal.NewFromString(v.TokenUSD)
		if !ok || mint != v.Mint || e != nil || !rate.IsPositive() || v.FirstInstruction < 0 || v.FirstInstruction > 1 || v.TotalLamports != "" || v.FirstLamports != "" || v.DueLamports != "" {
			return decimal.Zero, 0, decimal.Zero, chainreceipt.ErrReceiveMismatch
		}
		principal = amount.Shift(-6).Mul(rate)
	}
	gap, e := chainreceipt.MerchantShortfall(&model.ChainReceiveRequest{Purpose: chainreceipt.ReceiveMerchantPayment, AmountAtoms: total}, first)
	if e != nil || gap != due {
		return decimal.Zero, 0, decimal.Zero, chainreceipt.ErrReceiveMismatch
	}
	switch v.Responsibility {
	case SurplusPayer:
		usd = decimal.New(fee, -9).Mul(price).Truncate(2)
	case SurplusPlatform:
		usd = decimal.Zero
	default:
		return decimal.Zero, 0, decimal.Zero, chainreceipt.ErrReceiveMismatch
	}
	return
}

func (v Shortfall) Message() ([]byte, error) {
	_, _, usd, err := v.amounts()
	if err != nil || usd.StringFixed(2) != v.FeeUSD {
		return nil, chainreceipt.ErrReceiveMismatch
	}
	t, err := v.transfer()
	if err != nil {
		return nil, err
	}
	total, first, due := v.quantities()
	header := []string{"DexWallet SOL shortfall v1", "solana-devnet"}
	if t.AssetID != chainassets.SolanaDevnetSOL {
		header = []string{"DexWallet SPL shortfall v1", "solana-devnet", t.AssetID, v.Mint, "6", strconv.FormatInt(v.FirstInstruction, 10), v.TokenUSD}
	}
	terms := append(header, v.AccountIdx, v.AttemptIdx, v.RequestIdx, v.MerchantIdx, v.FirstSignature, first, total, due, v.Responsibility, v.PriorUSD, v.SOLUSD, v.FeeLamports, v.FeeUSD, strconv.FormatInt(v.ExpiresAt, 10), strconv.FormatInt(v.ValidUntil, 10))
	digest := sha256.Sum256([]byte(strings.Join(terms, "\n")))
	return t.Message(v.Sponsor, v.Blockhash, "dw-short:"+hex.EncodeToString(digest[:]))
}

func (s *Service) ReviewSolShortfall(ctx context.Context, actor Actor, in ReceiptMatch, previous, signature, fault string) error {
	return s.reviewShortfall(ctx, actor, in, previous, signature, fault, chainassets.SolanaDevnet)
}
func (s *Service) ReviewBaseShortfall(ctx context.Context, actor Actor, in ReceiptMatch, previous, signature, fault string) error {
	return s.reviewShortfall(ctx, actor, in, previous, signature, fault, chainassets.BaseSepolia)
}
func (s *Service) reviewShortfall(ctx context.Context, actor Actor, in ReceiptMatch, previous, signature, fault, network string) error {
	action := actionReviewShortfall
	if network == chainassets.TONTestnet {
		action = actionReviewTONShortfall
	} else if network == chainassets.BaseSepolia {
		action = actionReviewBaseShortfall
	}
	if actor.Realm != Admin || !s.localPaymentsEnabled {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	request, e1 := s.Decode(ReceiveRequestRealm, in.RequestIdx)
	first, e2 := s.Decode(TransferEventRealm, in.EventIdx)
	in.Reason = strings.TrimSpace(in.Reason)
	if e1 != nil || e2 != nil || !reasonOK(in.Reason) || in.Revision < 0 || len(in.Signature) > 88 || in.Signature == "" || len(previous) > 32 || len(signature) > 88 || (fault != SurplusPayer && fault != SurplusPlatform) {
		return apperror.New(apperror.InvalidArgument, nil)
	}
	target := &Account{Id: first}
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := s.check(ctx, m, actor, true, true); e != nil {
			return e
		}
		q, e := lockReceiveRequest(ctx, tx, request)
		if e != nil {
			return e
		}
		if e = checkReceiptRevision(ctx, tx, first, in.Signature, in.Revision); e != nil {
			return e
		}
		var old model.ChainReceiptShortfall
		e = tx.QueryRowCtx(ctx, &old, "SELECT * FROM chain_receipt_shortfall WHERE request_id=? ORDER BY id DESC LIMIT 1 FOR UPDATE", request)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		// A failure verdict identifies the exact chain transaction. A retry
		// proposal must be a separate request and cannot replay that verdict.
		if old.Id != 0 && old.Network != network || previous != old.AttemptIdx || old.State == ShortfallFeeReview && signature != old.TxSignature.String || old.State != ShortfallFeeReview && signature != "" {
			return chainreceipt.ErrReceiveConflict
		}
		prior := old.PriorUsd.Add(old.ChargedUsd)
		if old.State == ShortfallFeeReview {
			if old.FirstEventId != first || signature == "" || old.Responsibility == SurplusPlatform && fault != SurplusPlatform {
				return chainreceipt.ErrReceiveConflict
			}
			v, e := acceptedShortfall(old)
			if e != nil || v.FirstSignature != in.Signature {
				return chainreceipt.ErrReceiveMismatch
			}
			if e = resolveShortfall(ctx, tx, s.accounts, old, v, ShortfallFailed, fault, old.FinalSlot.Int64, sql.NullInt64{}); e != nil {
				return e
			}
			return s.audit(ctx, m, actor, action, TransferEventRealm, target, signature, ShortfallFailed+" "+fault, in.Reason, ResultSuccess)
		}
		if !s.supplementEnabled(network, q.AssetId) || q.ExpiresAt <= time.Now().Unix() || old.Id != 0 && old.State != ShortfallExpired && old.State != ShortfallFailed && !(old.State == ShortfallReady && old.FirstRevision != in.Revision && old.FirstEventId == first) {
			return chainreceipt.ErrReceiveConflict
		}
		p, e := chainreceipt.LockShortfall(ctx, tx, q, first)
		if e != nil {
			return e
		}
		if in.Signature != p.Signature {
			return chainreceipt.ErrReceiveMismatch
		}
		if e = chainreceipt.CheckShortfallGap(ctx, tx, q, p, ""); e != nil {
			return e
		}
		if old.State == ShortfallReady {
			if _, e = tx.ExecCtx(ctx, "UPDATE chain_receipt_shortfall SET state=? WHERE id=?", ShortfallExpired, old.Id); e != nil {
				return e
			}
		}
		var nonce [16]byte
		if _, e = rand.Read(nonce[:]); e != nil {
			return e
		}
		attempt := hex.EncodeToString(nonce[:])
		_, e = tx.ExecCtx(ctx, `INSERT INTO chain_receipt_shortfall(request_id,first_event_id,first_revision,previous_id,attempt_idx,responsibility,state,prior_usd,network) VALUES(?,?,?,?,?,?,?,?,?)`, request, first, in.Revision, old.Id, attempt, fault, ShortfallReady, prior.StringFixed(2), network)
		if e != nil {
			return e
		}
		return s.audit(ctx, m, actor, action, TransferEventRealm, target, previous, in.RequestIdx+" "+p.Signature+" "+attempt+" "+fault, in.Reason, ResultSuccess)
	})
	if err != nil {
		return s.failure(ctx, actor, action, TransferEventRealm, target, in.Reason, supplementError(err))
	}
	return nil
}

type shortfallRow struct {
	Memo string `db:"payment_reference"`
	model.ChainReceiptShortfall
	Wallet      string `db:"payer_owner"`
	Collector   string `db:"collector"`
	Total       string `db:"total"`
	Paid        string `db:"paid"`
	Incoming    string `db:"incoming"`
	Merchant    int64  `db:"beneficiary_id"`
	Asset       string `db:"asset"`
	Instruction int64  `db:"instruction"`
	Deadline    int64  `db:"expires_at"`
}

const shortfallDetails = `SELECT h.*,q.payment_reference,q.asset_id asset,e.instruction_index instruction,q.payer_owner,a.owner collector,q.amount_atoms total,e.amount_atoms paid,x.signature incoming,q.beneficiary_id,q.expires_at
 FROM chain_receipt_shortfall h JOIN chain_receive_request q ON h.request_id=q.id
 JOIN chain_receive_address a ON a.id=q.address_id JOIN chain_transfer_event e ON e.id=h.first_event_id
 JOIN chain_observed_transaction x ON x.id=e.transaction_id `

func (s *Service) shortfallView(r shortfallRow) (Shortfall, error) {
	v := Shortfall{Memo: r.Memo, ReceiveHash: r.TonReceiveHash.String, AttemptIdx: r.AttemptIdx, Wallet: r.Wallet, Collector: r.Collector, FirstSignature: r.Incoming, FirstInstruction: r.Instruction, ExpiresAt: r.Deadline, Responsibility: r.Responsibility, State: r.State, PriorUSD: r.PriorUsd.StringFixed(2), ChargedUSD: r.ChargedUsd.StringFixed(2), TxSignature: r.TxSignature.String}
	var err error
	if v.RequestIdx, err = s.Idx(ReceiveRequestRealm, r.RequestId); err != nil {
		return v, err
	}
	if v.MerchantIdx, err = s.Idx(MerchantProfile, r.Merchant); err != nil {
		return v, err
	}
	gap, err := chainreceipt.MerchantShortfall(&model.ChainReceiveRequest{Purpose: chainreceipt.ReceiveMerchantPayment, AmountAtoms: r.Total}, r.Paid)
	if r.Asset == chainassets.SolanaDevnetSOL {
		v.TotalLamports, v.FirstLamports, v.DueLamports = r.Total, r.Paid, gap
	} else {
		v.AssetID = r.Asset
		v.Mint, _ = chainassets.SolanaTokenMint(r.Asset)
		v.TotalAtoms, v.FirstAtoms, v.DueAtoms = r.Total, r.Paid, gap
	}
	return v, err
}

type ShortfallAccess struct {
	PublicKey                  string
	network                    string
	AssetID, Wallet, Signature string
	Until                      int64
}

func (s *Service) checkShortfallRead(actor user.Actor, a ShortfallAccess) (string, error) {
	idx, e := s.Idx(Product, actor.UserID)
	if e != nil || !s.localPaymentsEnabled || actor.UserID <= 0 || !s.supplementEnabled(a.network, shortfallAsset(a.AssetID)) || !validSupplementTime(a.Until) || !verifySupplement(a.network, a.Wallet, a.PublicKey, ShortfallInquiry(idx, a.Wallet, a.AssetID, a.Until), a.Signature) {
		return "", apperror.New(apperror.PermissionDenied, nil)
	}
	return idx, nil
}

func (s *Service) ListSolShortfalls(ctx context.Context, actor user.Actor, a ShortfallAccess, page int64) ([]Shortfall, bool, error) {
	a.network = chainassets.SolanaDevnet
	return s.listShortfalls(ctx, actor, a, page)
}
func (s *Service) ListBaseShortfalls(ctx context.Context, actor user.Actor, a ShortfallAccess, page int64) ([]Shortfall, bool, error) {
	a.network = chainassets.BaseSepolia
	return s.listShortfalls(ctx, actor, a, page)
}
func (s *Service) listShortfalls(ctx context.Context, actor user.Actor, a ShortfallAccess, page int64) ([]Shortfall, bool, error) {
	if _, e := s.checkShortfallRead(actor, a); e != nil {
		return nil, false, e
	}
	if page < 1 || page > 1000000 {
		return nil, false, apperror.New(apperror.InvalidArgument, nil)
	}
	var rows []shortfallRow
	err := s.store.conn.QueryRowsCtx(ctx, &rows, shortfallDetails+` WHERE h.network=? AND q.payer_owner=? AND q.asset_id=? AND NOT EXISTS(SELECT 1 FROM chain_receipt_shortfall n WHERE n.previous_id=h.id AND n.request_id=h.request_id)
 AND (h.state<>? OR (q.matched_event_id IS NULL AND q.expires_at>UNIX_TIMESTAMP())) ORDER BY h.id DESC LIMIT ? OFFSET ?`, a.network, a.Wallet, shortfallAsset(a.AssetID), ShortfallReady, PageSize+1, (page-1)*PageSize)
	if err != nil {
		return nil, false, err
	}
	out := make([]Shortfall, 0, len(rows))
	for _, r := range rows[:min(len(rows), PageSize)] {
		v, e := s.shortfallView(r)
		if e != nil {
			return nil, false, e
		}
		out = append(out, v)
	}
	return out, len(rows) > PageSize, nil
}

type ShortfallChain interface {
	PriceSolShortfall(context.Context, int64, chainassets.SolShortfallTransfer) (chainassets.SolShortfallPrice, error)
	CheckSolShortfall(context.Context, []byte, chainassets.SolShortfallTransfer, string, int64) error
}

func lockShortfall(ctx context.Context, tx sqlx.Session, id int64, attempt string) (*model.ChainReceiveRequest, model.ChainReceiptShortfall, error) {
	var h model.ChainReceiptShortfall
	q, e := lockReceiveRequest(ctx, tx, id)
	if e != nil {
		return nil, h, e
	}
	e = tx.QueryRowCtx(ctx, &h, "SELECT * FROM chain_receipt_shortfall WHERE request_id=? AND attempt_idx=? FOR UPDATE", id, attempt)
	return q, h, e
}

func validateShortfall(ctx context.Context, tx sqlx.Session, q *model.ChainReceiveRequest, h model.ChainReceiptShortfall, v Shortfall) error {
	total, first, gap := v.quantities()
	if q.PaymentReference != v.Memo || q.AssetId != shortfallAsset(v.AssetID) || time.Now().Unix() >= v.ValidUntil || q.ExpiresAt != v.ExpiresAt || h.AttemptIdx != v.AttemptIdx || q.AmountAtoms != total || h.Responsibility != v.Responsibility || h.PriorUsd.StringFixed(2) != v.PriorUSD {
		return chainreceipt.ErrReceiveConflict
	}
	p, e := chainreceipt.LockShortfall(ctx, tx, q, h.FirstEventId)
	if e != nil {
		return e
	}
	if p.Signature != v.FirstSignature || p.SourceOwner != v.Wallet || p.RecipientOwner != v.Collector || p.AmountAtoms != first || p.InstructionIndex != v.FirstInstruction {
		return chainreceipt.ErrReceiveMismatch
	}
	due, e := chainreceipt.MerchantShortfall(q, p.AmountAtoms)
	if e != nil || due != gap {
		return chainreceipt.ErrReceiveMismatch
	}
	if e = checkReceiptRevision(ctx, tx, p.Id, p.Signature, h.FirstRevision); e != nil {
		return e
	}
	return chainreceipt.CheckShortfallGap(ctx, tx, q, p, "")
}

func (s *Service) QuoteSolShortfall(ctx context.Context, chain ShortfallChain, actor user.Actor, a ShortfallAccess, attempt string) (Shortfall, error) {
	a.network = chainassets.SolanaDevnet
	return s.quoteShortfall(ctx, actor, a, attempt, func(v *Shortfall) error {
		t, e := v.transfer()
		if e != nil {
			return apperror.New(apperror.Conflict, e)
		}
		price, e := chain.PriceSolShortfall(ctx, actor.UserID, t)
		if e != nil {
			return e
		}
		v.TokenUSD = price.TokenUSD
		v.Sponsor, v.Blockhash, v.FeeLamports, v.SOLUSD, v.ValidUntil = price.Sponsor, price.Blockhash, strconv.FormatInt(price.Fee, 10), price.SOLUSD, min(price.ValidUntil, v.ExpiresAt)
		_, _, fee, e := v.amounts()
		if e != nil {
			return e
		}
		v.FeeUSD = fee.StringFixed(2)
		msg, e := v.Message()
		if e != nil {
			return e
		}
		return chain.CheckSolShortfall(ctx, msg, t, v.Sponsor, price.Fee)
	})
}
func (s *Service) quoteShortfall(ctx context.Context, actor user.Actor, a ShortfallAccess, attempt string, price func(*Shortfall) error) (Shortfall, error) {
	var v Shortfall
	idx, err := s.checkShortfallRead(actor, a)
	if err != nil {
		return v, err
	}
	var r shortfallRow
	err = s.store.conn.QueryRowCtx(ctx, &r, shortfallDetails+" WHERE h.attempt_idx=? AND q.payer_owner=? AND q.asset_id=? AND h.state=?", attempt, a.Wallet, shortfallAsset(a.AssetID), ShortfallReady)
	if err != nil {
		return v, supplementError(err)
	}
	v, err = s.shortfallView(r)
	if err != nil {
		return v, err
	}

	if r.Network != a.network || v.ExpiresAt <= time.Now().Unix() {
		return v, apperror.New(apperror.Conflict, nil)
	}
	v.AccountIdx = idx
	v.ExecutionEnabled = s.shortfallEnabled(shortfallAsset(v.AssetID))
	if e := price(&v); e != nil {
		return v, e
	}
	raw, e := json.Marshal(v)
	if e != nil {
		return v, e
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		q, h, e := lockShortfall(ctx, tx, r.RequestId, attempt)
		if e != nil {
			return e
		}
		if h.State != ShortfallReady || !validSupplementTime(a.Until) {
			return chainreceipt.ErrReceiveConflict
		}
		if e = validateShortfall(ctx, tx, q, h, v); e != nil {
			return e
		}
		if !v.ExecutionEnabled {
			return nil
		}
		_, e = tx.ExecCtx(ctx, "UPDATE chain_receipt_shortfall SET quote_json=? WHERE id=?", string(raw), h.Id)
		return e
	})
	return v, supplementError(err)
}

func acceptedShortfall(h model.ChainReceiptShortfall) (Shortfall, error) {
	var v Shortfall
	if !h.QuoteJson.Valid || json.Unmarshal([]byte(h.QuoteJson.String), &v) != nil || v.AttemptIdx != h.AttemptIdx || v.Responsibility != h.Responsibility || v.PriorUSD != h.PriorUsd.StringFixed(2) || !v.ExecutionEnabled {
		return v, chainreceipt.ErrReceiveMismatch
	}
	if h.Network == chainassets.TONTestnet {
		_, r, e := v.tonCall(h.WalletSignature, h.TonOrderSignature.String)
		if e == nil && h.State != ShortfallReady && h.TonAuthHash.String != r.AuthHash {
			return v, chainreceipt.ErrReceiveMismatch
		}
		return v, e
	}
	if h.Network == chainassets.BaseSepolia {
		_, _, err := v.baseCall(h.WalletSignature)
		return v, err
	}
	msg, e := v.Message()
	if h.Network != chainassets.SolanaDevnet || e != nil || !verifySurplusSignature(v.Wallet, string(msg), h.WalletSignature) {
		return v, apperror.New(apperror.PermissionDenied, nil)
	}
	return v, nil
}

func (s *Service) AuthorizeSolShortfall(ctx context.Context, actor user.Actor, attempt, sig string) (Shortfall, error) {
	return s.authorizeShortfall(ctx, shortfallAdmission{}, actor, attempt, sig)
}

type shortfallAdmission struct {
	base     BaseShortfallChain
	ton      TONShortfallChain
	orderSig string
}

func (s *Service) authorizeShortfall(ctx context.Context, admission shortfallAdmission, actor user.Actor, attempt, sig string) (Shortfall, error) {
	var v Shortfall
	network, limit := chainassets.SolanaDevnet, 88
	if admission.ton != nil {
		network, limit = chainassets.TONTestnet, 128
		if len(admission.orderSig) != 128 {
			return v, apperror.New(apperror.PermissionDenied, nil)
		}
	} else if admission.base != nil {
		network, limit = chainassets.BaseSepolia, 132
	}
	if !s.localPaymentsEnabled || len(attempt) != 32 || len(sig) > limit || sig == "" {
		return v, apperror.New(apperror.PermissionDenied, nil)
	}
	idx, err := s.Idx(Product, actor.UserID)
	if err != nil {
		return v, err
	}
	var existing model.ChainReceiptShortfall
	if err = s.store.conn.QueryRowCtx(ctx, &existing, "SELECT * FROM chain_receipt_shortfall WHERE attempt_idx=? AND network=?", attempt, network); err != nil {
		return v, supplementError(err)
	}
	request := existing.RequestId
	if admission.ton != nil {
		if existing.TonOrderSignature.Valid && existing.TonOrderSignature.String != admission.orderSig {
			return v, chainreceipt.ErrReceiveConflict
		}
		existing.TonOrderSignature = sql.NullString{Valid: true, String: admission.orderSig}
	}
	if (admission.base != nil || admission.ton != nil) && existing.State == ShortfallReady {
		existing.WalletSignature = sig
		preview, e := acceptedShortfall(existing)
		if e != nil {
			return v, e
		}
		if preview.AccountIdx != idx || !s.shortfallEnabled(preview.AssetID) || preview.ValidUntil <= time.Now().Unix() {
			return v, apperror.New(apperror.PermissionDenied, nil)
		}
		if admission.ton != nil {
			q, r, e := preview.tonCall(sig, admission.orderSig)
			if e != nil {
				return v, e
			}
			if e = admission.ton.AdmitTONDeposit(ctx, actor.UserID, q, sig); e != nil {
				return v, e
			}
			existing.TonAuthHash = sql.NullString{String: r.AuthHash, Valid: true}
		} else {
			q, data, e := preview.baseCall(sig)
			if e != nil {
				return v, e
			}
			if e = admission.base.AdmitBaseDeposit(ctx, actor.UserID, q, data); e != nil {
				return v, e
			}
		}
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		u, e := s.users.CheckActorInSession(ctx, tx, actor)
		if e != nil {
			return e
		}
		q, h, e := lockShortfall(ctx, tx, request, attempt)
		if e != nil {
			return e
		}
		if h.Network != network || h.QuoteJson != existing.QuoteJson || h.WalletSignature != "" && (h.WalletSignature != sig || h.TonOrderSignature != existing.TonOrderSignature || h.UserId.Int64 != actor.UserID) {
			return chainreceipt.ErrReceiveConflict
		}
		h.WalletSignature = sig
		if h.State == ShortfallReady {
			h.TonOrderSignature, h.TonAuthHash = existing.TonOrderSignature, existing.TonAuthHash
		}
		if v, e = acceptedShortfall(h); e != nil {
			return e
		}
		if v.AccountIdx != idx || !s.shortfallEnabled(q.AssetId) {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		if h.State != ShortfallReady {
			v.ReceiveHash = h.TonReceiveHash.String
			v.State, v.TxSignature, v.ChargedUSD = h.State, h.TxSignature.String, h.ChargedUsd.StringFixed(2)
			return nil
		}
		if e = validateShortfall(ctx, tx, q, h, v); e != nil {
			return e
		}
		if id, e := s.Decode(MerchantProfile, v.MerchantIdx); e != nil || id != q.BeneficiaryId {
			return chainreceipt.ErrReceiveMismatch
		}
		var merchant string
		if e = tx.QueryRowCtx(ctx, &merchant, "SELECT state FROM merchant_profile WHERE id=? FOR SHARE", q.BeneficiaryId); e != nil {
			return e
		}
		if merchant != Active {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		policy, acceptedAt, e := transfer.ReadPolicy(ctx, sqlx.NewSqlConnFromSession(tx), u)
		if e != nil {
			return e
		}
		principal, _, fee, e := v.amounts()
		if e != nil {
			return e
		}
		// Count only the new principal. Apply the minimum to its exact
		// value before reserving the daily budget in cents.
		if e = policy.CheckMerchantPayment(principal); e != nil {
			return e
		}
		var hold sql.NullInt64
		if fee.IsPositive() {
			id, e := s.accounts.Hold(ctx, tx, account.HoldRequest{BusinessType: shortfallBusiness(h.Network), BusinessID: h.Id, UserID: actor.UserID, Amount: fee})
			if e != nil {
				return e
			}
			hold = sql.NullInt64{Int64: id, Valid: true}
		}
		_, e = tx.ExecCtx(ctx, "UPDATE chain_receipt_shortfall SET state=?,user_id=?,wallet_signature=?,ton_order_signature=?,ton_auth_hash=?,hold_id=?,limit_usd=?,accepted_at=? WHERE id=?", ShortfallAuthorized, actor.UserID, sig, h.TonOrderSignature, h.TonAuthHash, hold, principal.RoundCeil(2).StringFixed(2), acceptedAt, h.Id)
		v.State = ShortfallAuthorized
		return e
	})
	return v, supplementError(err)
}
