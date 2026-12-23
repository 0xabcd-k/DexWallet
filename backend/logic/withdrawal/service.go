// Package withdrawal owns USD withdrawal orders, their holds and final settlement.
package withdrawal

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	Quoted        = "quoted"
	PendingReview = "pending_review"
	Ready         = "ready"
	Rejected      = "rejected"
	Cancelled     = "cancelled"
	Expired       = "expired"
	Approve       = "approve"
	Reject        = "reject"
)

var usdSyntax = regexp.MustCompile(`^(0|[1-9][0-9]{0,17})(\.[0-9]{1,2})?$`)

type Config struct {
	EnableTONUSDT bool                             `json:",optional"`
	EnableTON     bool                             `json:",optional"`
	TONPreview    *chainassets.TONWithdrawalConfig `json:",optional"`

	NileUSDTEnergyLimitSun int64  `json:",optional"`
	EnableNileTRX          bool   `json:",optional"`
	NileTRXPreviewTreasury string `json:",optional"`
	EnableBaseUSDCPreview  bool   `json:",optional"`
	EnableBaseUSDC         bool   `json:",optional"`
	EnableBaseETH          bool   `json:",optional"`
	BaseETHPreviewTreasury string `json:",optional"`
	TestUSDTMint           string `json:",optional"`
	EnableUSDC             bool   `json:",optional"`
	Treasury               string `json:",optional"`
	MinUSD                 string `json:",default=5"`
	MaxUSD                 string
	Risk                   risk.Config `json:",optional"`
}

// TestUSDTAssetID pins one token in the Devnet catalog for new withdrawals.
func (c *Config) TestUSDTAssetID() string {
	if c == nil || c.TestUSDTMint == "" {
		return ""
	}
	return chainassets.SolanaDevnetTestUSDTPrefix + c.TestUSDTMint
}

func (c *Config) Check(env, mode string) error {
	if c == nil {
		return nil
	}
	if env != "local" || mode != "dev" {
		return fmt.Errorf("withdrawals require local development")
	}
	if c.EnableTONUSDT && (c.TONPreview == nil || c.TONPreview.JettonFeeBudgetNano <= 0) {
		return fmt.Errorf("TON USDT orders require a positive Jetton fee budget")
	}
	if c.EnableTON && c.TONPreview == nil {
		return fmt.Errorf("TON orders require TON preview configuration")
	}
	if c.TONPreview != nil {
		if err := c.TONPreview.Check(); err != nil {
			return err
		}
	}
	if c.NileUSDTEnergyLimitSun < 0 {
		return fmt.Errorf("invalid Nile USDT Energy fee limit")
	}
	if (c.EnableNileTRX || c.NileUSDTEnergyLimitSun > 0) && c.NileTRXPreviewTreasury == "" {
		return fmt.Errorf("Nile withdrawals require the platform treasury")
	}
	if c.NileTRXPreviewTreasury != "" {
		if _, err := tronnative.AddressBytes(c.NileTRXPreviewTreasury); err != nil {
			return fmt.Errorf("invalid Nile preview treasury: %w", err)
		}
	}
	if c.BaseETHPreviewTreasury != "" {
		if err := chainassets.CheckBaseWithdrawalTreasury(c.BaseETHPreviewTreasury); err != nil {
			return err
		}
	}
	if (c.EnableBaseETH || c.EnableBaseUSDC || c.EnableBaseUSDCPreview) && c.BaseETHPreviewTreasury == "" {
		return fmt.Errorf("Base withdrawals require the Base treasury")
	}
	if c.EnableTON || c.EnableTONUSDT || c.NileUSDTEnergyLimitSun > 0 || c.EnableNileTRX || c.EnableBaseETH || c.EnableBaseUSDC || c.Treasury != "" {
		if c.Risk.Mode != risk.ModeMock {
			return fmt.Errorf("withdrawals require explicit mock risk")
		}
		if err := c.Risk.Check(env, mode); err != nil {
			return err
		}
	}
	if c.Treasury != "" {
		if err := chainassets.CheckSolWithdrawalTreasury(c.Treasury); err != nil {
			return err
		}
	} else if c.EnableUSDC || c.TestUSDTMint != "" || (c.BaseETHPreviewTreasury == "" && c.NileTRXPreviewTreasury == "" && c.TONPreview == nil) {
		return fmt.Errorf("withdrawal treasury required")
	}
	if c.TestUSDTMint != "" {
		if _, ok := chainassets.SolanaTokenMint(c.TestUSDTAssetID()); !ok {
			return fmt.Errorf("invalid withdrawal test USDT mint")
		}
	}
	min, _ := decimal.NewFromString(c.MinUSD)
	max, _ := decimal.NewFromString(c.MaxUSD)
	if !usdSyntax.MatchString(c.MinUSD) || !usdSyntax.MatchString(c.MaxUSD) || !min.IsPositive() || max.LessThan(min) {
		return fmt.Errorf("invalid test withdrawal limits")
	}
	return nil
}

type Quoter interface {
	QuoteWithdrawal(context.Context, int64, string, string, string, decimal.Decimal) (chainassets.WithdrawalTerms, error)
}
type Service struct {
	conn     sqlx.SqlConn
	db       *transaction.Runner
	users    *user.Service
	ledger   *account.Service
	channel  Quoter
	cfg      *Config
	assessor risk.Assessor
}

func New(conn sqlx.SqlConn, db *transaction.Runner, users *user.Service, ledger *account.Service, channel Quoter, c *Config) *Service {
	s := &Service{conn: conn, db: db, users: users, ledger: ledger, channel: channel, cfg: c}
	if c != nil {
		s.assessor = c.Risk.Assessor()
	}
	return s
}
func (c *Config) sender(assetID string) string {
	if (assetID == chainassets.TONTestnetNative || assetID == chainassets.TONDepositTestUSDT) && c.TONPreview != nil {
		// Invalid configuration cannot match the validated sender on a saved order.
		address, _ := c.TONPreview.TreasuryAddress()
		return address
	}
	if chainassets.IsNileWithdrawalAsset(assetID) {
		return c.NileTRXPreviewTreasury
	}
	if chainassets.IsBaseWithdrawalAsset(assetID) {
		return strings.ToLower(c.BaseETHPreviewTreasury)
	}
	return c.Treasury
}
func (s *Service) allowed(assetID string, amount decimal.Decimal) error {
	if assetID == chainassets.TONDepositTestUSDT {
		if s.cfg == nil || !s.cfg.EnableTONUSDT || s.cfg.TONPreview == nil || s.cfg.TONPreview.JettonFeeBudgetNano <= 0 {
			return apperror.New(apperror.ServiceUnavailable, nil)
		}
		return s.cfg.checkAmount(amount)
	}
	if assetID == chainassets.TONTestnetNative {
		if s.cfg == nil || !s.cfg.EnableTON || s.cfg.TONPreview == nil {
			return apperror.New(apperror.ServiceUnavailable, nil)
		}
		return s.cfg.checkAmount(amount)
	}
	if chainassets.IsNileWithdrawalAsset(assetID) {
		if s.cfg == nil || (assetID == chainassets.TRONNileTRX && !s.cfg.EnableNileTRX) || (assetID == chainassets.NileWithdrawalUSDT && s.cfg.NileUSDTEnergyLimitSun == 0) {
			return apperror.New(apperror.ServiceUnavailable, nil)
		}
		return s.cfg.checkAmount(amount)
	}
	if chainassets.IsBaseWithdrawalAsset(assetID) {
		if s.cfg == nil || (assetID == chainassets.BaseSepoliaETH && !s.cfg.EnableBaseETH) || (assetID == baseusdc.AssetID && !s.cfg.EnableBaseUSDC) {
			return apperror.New(apperror.ServiceUnavailable, nil)
		}
		return s.cfg.checkAmount(amount)
	}
	if assetID == "" || (assetID != chainassets.SolanaDevnetSOL && assetID != chainassets.SolanaDevnetUSDC && assetID != s.cfg.TestUSDTAssetID()) {
		return apperror.New(apperror.InvalidArgument, nil)
	}
	if s.cfg == nil || s.cfg.Treasury == "" || (assetID == chainassets.SolanaDevnetUSDC && !s.cfg.EnableUSDC) {
		return apperror.New(apperror.ServiceUnavailable, nil)
	}
	return s.cfg.checkAmount(amount)
}

func (c *Config) checkAmount(amount decimal.Decimal) error {
	min, _ := decimal.NewFromString(c.MinUSD)
	max, _ := decimal.NewFromString(c.MaxUSD)
	if amount.LessThan(min) || amount.GreaterThan(max) {
		return apperror.New(apperror.InvalidArgument, fmt.Errorf("outside withdrawal limits"))
	}
	return nil
}

func (c *Config) BaseETHPreviewAmount(raw string) (decimal.Decimal, error) {
	if c == nil || c.BaseETHPreviewTreasury == "" {
		return decimal.Zero, apperror.New(apperror.ServiceUnavailable, nil)
	}
	return c.PreviewAmount(raw)
}

func (c *Config) PreviewAmount(raw string) (decimal.Decimal, error) {
	if !usdSyntax.MatchString(raw) {
		return decimal.Zero, apperror.New(apperror.InvalidArgument, nil)
	}
	amount, _ := decimal.NewFromString(raw)
	return amount, c.checkAmount(amount)
}
func (s *Service) Quote(ctx context.Context, a user.Actor, address, raw string) (*model.UsdWithdrawal, error) {
	return s.QuoteAsset(ctx, a, chainassets.SolanaDevnetSOL, address, raw)
}
func (s *Service) QuoteAsset(ctx context.Context, a user.Actor, assetID, address, raw string) (*model.UsdWithdrawal, error) {
	return s.QuoteOrder(ctx, a, QuoteRequest{AssetID: assetID, Recipient: address, TotalUSD: raw})
}

type QuoteRequest struct{ AssetID, Recipient, TotalUSD, PublicKey string }

func (s *Service) QuoteOrder(ctx context.Context, a user.Actor, request QuoteRequest) (*model.UsdWithdrawal, error) {
	assetID, address, raw := request.AssetID, request.Recipient, request.TotalUSD
	if request.PublicKey != "" && assetID != chainassets.TONTestnetNative && assetID != chainassets.TONDepositTestUSDT {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	if assetID == "" {
		assetID = chainassets.SolanaDevnetSOL
	}
	if !usdSyntax.MatchString(raw) {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	total, _ := decimal.NewFromString(raw)
	if err := s.allowed(assetID, total); err != nil {
		return nil, err
	}
	if assetID == chainassets.TONTestnetNative {
		return s.quoteTON(ctx, a.UserID, request, total)
	}
	if assetID == chainassets.TONDepositTestUSDT {
		return s.quoteTONUSDT(ctx, a.UserID, request, total)
	}
	sender := s.cfg.sender(assetID)
	var err error
	var terms chainassets.WithdrawalTerms
	if assetID == chainassets.NileWithdrawalUSDT {
		channel, ok := s.channel.(interface {
			QuoteNileUSDTWithdrawal(context.Context, int64, string, string, decimal.Decimal, int64) (chainassets.WithdrawalTerms, error)
		})
		if !ok {
			return nil, apperror.New(apperror.ServiceUnavailable, nil)
		}
		terms, err = channel.QuoteNileUSDTWithdrawal(ctx, a.UserID, sender, address, total, s.cfg.NileUSDTEnergyLimitSun)
	} else {
		terms, err = s.channel.QuoteWithdrawal(ctx, a.UserID, assetID, sender, address, total)
	}
	if err != nil {
		return nil, err
	}
	row := &model.UsdWithdrawal{UserId: a.UserID, AssetId: assetID, Sender: sender, Recipient: address, TotalUsd: total, UsdPerCoin: terms.Rate, NetAtoms: terms.NetAtoms, FeeAtoms: terms.FeeAtoms, FirstReceiptFeeAtoms: terms.FirstReceiptFeeAtoms, ActivationFeeSun: terms.ActivationFeeSun, RateVersion: terms.RateVersion, RateSource: terms.RateSource, ExpiresAt: terms.ExpiresAt, Status: Quoted, FailureFeeRule: failureRule(assetID)}
	if terms.CreateATA {
		row.CreateAta = 1
	}
	if chainassets.IsBaseWithdrawalAsset(assetID) {
		row.Recipient = strings.ToLower(address)
	}
	if assetID == chainassets.NileWithdrawalUSDT {
		row.EnergyLimitSun = sql.NullInt64{Int64: s.cfg.NileUSDTEnergyLimitSun, Valid: true}
		row.EstimatedEnergySun = sql.NullInt64{Int64: terms.EstimatedEnergySun, Valid: true}
	}
	if chainassets.IsBaseWithdrawalAsset(assetID) || chainassets.IsNileWithdrawalAsset(assetID) {
		row.EstimatedFeeAtoms = decimal.NewNullDecimal(terms.EstimatedFeeAtoms)
	}
	if assetID != chainassets.SolanaDevnetSOL && assetID != chainassets.BaseSepoliaETH && assetID != chainassets.TRONNileTRX {
		row.GasUsdPerCoin = decimal.NewNullDecimal(terms.GasRate)
	}
	return s.insertQuote(ctx, row)
}
func (s *Service) insertQuote(ctx context.Context, row *model.UsdWithdrawal) (*model.UsdWithdrawal, error) {
	result, err := model.NewUsdWithdrawalModel(s.conn).Insert(ctx, row)
	if err != nil {
		return nil, err
	}
	row.Id, err = result.LastInsertId()
	return row, err
}
func (s *Service) Detail(ctx context.Context, owner, id int64) (*model.UsdWithdrawal, error) {
	row, err := model.NewUsdWithdrawalModel(s.conn).FindOne(ctx, id)
	if errors.Is(err, sql.ErrNoRows) || err == nil && row.UserId != owner {
		return nil, apperror.New(apperror.NotFound, nil)
	}
	return row, err
}
func locked(ctx context.Context, tx sqlx.Session, id int64) (*model.UsdWithdrawal, error) {
	var row model.UsdWithdrawal
	err := tx.QueryRowCtx(ctx, &row, "SELECT * FROM usd_withdrawal WHERE id=? FOR UPDATE", id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, apperror.New(apperror.NotFound, nil)
	}
	return &row, err
}
func (s *Service) Confirm(ctx context.Context, a user.Actor, id int64, consent string) (*model.UsdWithdrawal, error) {
	return s.ConfirmOrder(ctx, a, id, consent, "")
}

func (s *Service) ConfirmOrder(ctx context.Context, a user.Actor, id int64, consent, storageRule string) (*model.UsdWithdrawal, error) {
	orig, err := s.Detail(ctx, a.UserID, id)
	if err != nil {
		return nil, err
	}
	if orig.Status != Quoted {
		return orig, nil
	}
	if storageRule != orig.TonStorageRule || (orig.AssetId == chainassets.TONDepositTestUSDT && storageRule != TONUSDTSuccessRule) {
		return nil, apperror.New(apperror.Conflict, fmt.Errorf("confirm the quoted Jetton storage terms"))
	}
	legacyNoFee := consent == "" && (orig.AssetId == chainassets.SolanaDevnetSOL || orig.AssetId == chainassets.TONDepositTestUSDT)
	if orig.FailureFeeRule != consent || (!legacyNoFee && consent != failureRule(orig.AssetId)) {
		return nil, apperror.New(apperror.Conflict, fmt.Errorf("confirm the quoted failure fee terms"))
	}
	if err = s.allowed(orig.AssetId, orig.TotalUsd); err != nil {
		return nil, err
	}
	if orig.Sender != s.cfg.sender(orig.AssetId) || !time.Now().Before(orig.ExpiresAt) {
		return nil, apperror.New(apperror.Conflict, nil)
	}
	decision, err := s.assessor.Assess(ctx, risk.Request{UserID: a.UserID, Amount: orig.TotalUsd})
	if err == nil {
		err = decision.Validate()
	}
	if err != nil {
		return nil, apperror.New(apperror.ServiceUnavailable, err)
	}
	err = s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		u, err := s.users.CheckActorInSession(ctx, tx, a)
		if err != nil {
			return err
		}
		r, err := locked(ctx, tx, id)
		if err != nil {
			return err
		}
		if r.UserId != a.UserID {
			return apperror.New(apperror.NotFound, nil)
		}
		if r.Status != Quoted {
			return nil
		}
		now := time.Now().UTC()
		if !now.Before(r.ExpiresAt) {
			return apperror.New(apperror.Conflict, fmt.Errorf("quote expired"))
		}
		if user.USDWithdrawal.Blocked(u.TransactionRestrictions) {
			return apperror.New(apperror.TransactionRestricted, nil)
		}
		if u.PaymentRestrictedUntil.Valid && now.Before(u.PaymentRestrictedUntil.Time) {
			return apperror.New(apperror.PaymentRestricted, nil)
		}
		if err = s.allowed(r.AssetId, r.TotalUsd); err != nil {
			return err
		}
		hold, err := s.ledger.Hold(ctx, tx, account.HoldRequest{UserID: a.UserID, BusinessType: account.BusinessWithdrawal, BusinessID: id, Amount: r.TotalUsd})
		if err != nil {
			return err
		}
		status := Ready
		if decision.Action == risk.Review {
			status = PendingReview
		}
		result, err := tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?, hold_id=?, risk_decision=?, risk_version=?, risk_reason=? WHERE id=? AND expires_at>UTC_TIMESTAMP(3)", status, hold, decision.Action, decision.Version, decision.Reason, id)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err == nil && n != 1 {
			return apperror.New(apperror.Conflict, fmt.Errorf("quote expired during hold"))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Detail(ctx, a.UserID, id)
}
func (s *Service) Cancel(ctx context.Context, a user.Actor, id int64) (*model.UsdWithdrawal, error) {
	err := s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if _, err := s.users.CheckActorInSession(ctx, tx, a); err != nil {
			return err
		}
		r, err := locked(ctx, tx, id)
		if err != nil {
			return err
		}
		if r.UserId != a.UserID {
			return apperror.New(apperror.NotFound, nil)
		}
		switch r.Status {
		case Cancelled:
			return nil
		case Ready, PendingReview:
			if _, err = s.ledger.Release(ctx, tx, r.HoldId.Int64, accounts.HoldCancelled); err != nil {
				return err
			}
		default:
			return apperror.New(apperror.Conflict, nil)
		}
		_, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=? WHERE id=?", Cancelled, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Detail(ctx, a.UserID, id)
}

// ReviewInSession runs in the same transaction as administrator authorization and audit.
func (s *Service) ReviewInSession(ctx context.Context, tx sqlx.Session, id, admin int64, decision, reason string) (*model.UsdWithdrawal, bool, error) {
	reason = strings.TrimSpace(reason)
	if (decision != Approve && decision != Reject && decision != OrdinaryFailure && decision != PlatformFault) || reason == "" || utf8.RuneCountInString(reason) > 512 {
		return nil, false, apperror.New(apperror.InvalidArgument, nil)
	}
	r, err := locked(ctx, tx, id)
	if err != nil {
		return nil, false, err
	}
	if decision == OrdinaryFailure || decision == PlatformFault {
		return s.reviewFailure(ctx, tx, r, admin, decision, reason)
	}
	status := Rejected
	if decision == Approve {
		status = Ready
	}
	if r.Status != PendingReview {
		// An approved order can already have advanced by the time the same
		// administrator retries a lost response. The original review is immutable.
		priorDecision := Approve
		if r.Status == Rejected {
			priorDecision = Reject
		}
		if r.ReviewerId.Valid && r.ReviewerId.Int64 == admin && r.ReviewReason == reason && decision == priorDecision {
			return r, false, nil
		}
		return nil, false, apperror.New(apperror.Conflict, nil)
	}
	if decision == Approve {
		if err = s.allowed(r.AssetId, r.TotalUsd); err != nil {
			return nil, false, err
		}
		// The quote deadline applies to user acceptance. Review records authorization
		// for those same terms; the payout must check executable terms again.
		if r.Sender != s.cfg.sender(r.AssetId) {
			return nil, false, apperror.New(apperror.Conflict, fmt.Errorf("withdrawal treasury changed"))
		}
	}
	if status != Ready {
		if _, err = s.ledger.Release(ctx, tx, r.HoldId.Int64, accounts.HoldRejected); err != nil {
			return nil, false, err
		}
	}
	_, err = tx.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?,reviewer_id=?,review_reason=? WHERE id=?", status, admin, reason, id)
	r.Status = status
	r.ReviewerId = sql.NullInt64{Int64: admin, Valid: true}
	r.ReviewReason = reason
	return r, true, err
}
func (s *Service) Page(ctx context.Context, owner, before, limit int64) ([]model.UsdWithdrawal, int64, error) {
	if before < 0 || limit < 1 || limit > 100 {
		return nil, 0, apperror.New(apperror.InvalidArgument, nil)
	}
	query := "SELECT * FROM usd_withdrawal WHERE "
	args := []any{}
	if owner == 0 {
		query += "status IN (?,?)"
		args = append(args, PendingReview, FailureReview)
	} else {
		query += "user_id=? AND hold_id IS NOT NULL"
		args = append(args, owner)
	}
	if before != 0 {
		query += " AND id<?"
		args = append(args, before)
	}
	var rows []model.UsdWithdrawal
	err := s.conn.QueryRowsCtx(ctx, &rows, query+" ORDER BY id DESC LIMIT ?", append(args, limit+1)...)
	if err != nil {
		return nil, 0, err
	}
	if int64(len(rows)) > limit {
		return rows[:limit], rows[limit-1].Id, nil
	}
	return rows, 0, nil
}
