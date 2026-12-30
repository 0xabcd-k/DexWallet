package account

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	model "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	driver "github.com/go-sql-driver/mysql"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type Side string

const (
	SideCredit Side = "credit"
	SideDebit  Side = "debit"
)

type BusinessType string

const (
	BusinessRewardTransfer         BusinessType = "reward_transfer"
	BusinessDraw                   BusinessType = "point_draw"
	BusinessTransfer               BusinessType = "transfer"
	BusinessDeposit                BusinessType = "deposit"
	BusinessReward                 BusinessType = "reward"
	BusinessCombinedTONReturn      BusinessType = "combined_ton_return"
	BusinessCombinedTONPrincipal   BusinessType = model.CombinedTONPrincipal
	BusinessCombinedBasePrincipal  BusinessType = model.CombinedBasePrincipal
	BusinessCombinedSolPrincipal   BusinessType = model.CombinedSolPrincipal
	BusinessCombinedReturnATA      BusinessType = "combined_return_ata"
	BusinessCombinedBaseReturn     BusinessType = "combined_base_return"
	BusinessCombinedSolReturn      BusinessType = "combined_sol_return"
	BusinessCombinedSolFailure     BusinessType = "combined_sol_failure"
	BusinessTONMerchantFailure     BusinessType = "ton_merchant_failure"
	BusinessTONMerchantChange      BusinessType = "ton_merchant_change"
	BusinessTONDepositGasFee       BusinessType = "ton_deposit_gas_fee"
	BusinessBaseDepositGasFee      BusinessType = "base_deposit_gas_fee"
	BusinessBaseGasFee             BusinessType = "base_gas_fee"
	BusinessTONShortfallFee        BusinessType = "ton_shortfall_fee"
	BusinessBaseShortfallFee       BusinessType = "base_shortfall_fee"
	BusinessSolShortfallFee        BusinessType = "sol_shortfall_fee"
	BusinessSolGasFee              BusinessType = "sol_gas_fee"
	BusinessWithdrawalFee          BusinessType = "withdrawal_fee"
	BusinessWithdrawal             BusinessType = "withdrawal"
	BusinessMerchantTONRefund      BusinessType = "merchant_ton_refund"
	BusinessMerchantBaseRefund     BusinessType = "merchant_base_refund"
	BusinessMerchantNileSettlement BusinessType = "merchant_nile_settlement"
	BusinessMerchantTONSettlement  BusinessType = "merchant_ton_settlement"
	BusinessMerchantTONFee         BusinessType = "merchant_ton_settlement_fee"
	BusinessMerchantNileFee        BusinessType = "merchant_nile_settlement_fee"
	BusinessMerchantBaseSettlement BusinessType = "merchant_base_settlement"
	BusinessMerchantBaseFee        BusinessType = "merchant_base_settlement_fee"
	BusinessMerchantSolSettlement  BusinessType = "merchant_sol_settlement"
	BusinessMerchantSolFee         BusinessType = "merchant_sol_settlement_fee"
	BusinessMerchantSolRefund      BusinessType = "merchant_sol_refund"
	BusinessMerchantRefund         BusinessType = "merchant_refund"
	BusinessPayment                BusinessType = "payment"
)

// Both rendering and exact statement lookup use the same business ID namespaces.
var businessIDKinds = map[BusinessType]idcodec.Kind{
	BusinessMerchantTONRefund:      idcodec.MerchantTONRefund,
	BusinessMerchantBaseRefund:     idcodec.MerchantBaseRefund,
	BusinessMerchantTONFee:         idcodec.TONSettlementAttempt,
	BusinessMerchantNileFee:        idcodec.NileSettlementAttempt,
	BusinessMerchantBaseFee:        idcodec.BaseSettlementAttempt,
	BusinessMerchantSolSettlement:  idcodec.MerchantSolSettlement,
	BusinessMerchantBaseSettlement: idcodec.MerchantSolSettlement,
	BusinessMerchantNileSettlement: idcodec.MerchantSolSettlement,
	BusinessMerchantTONSettlement:  idcodec.MerchantSolSettlement,
	BusinessMerchantSolFee:         idcodec.SolSettlementAttempt,
	BusinessMerchantSolRefund:      idcodec.MerchantSolRefund,
	BusinessMerchantRefund:         idcodec.MerchantRefund,
	BusinessRewardTransfer:         idcodec.RewardTransfer,
	BusinessDraw:                   idcodec.PointDraw,
	BusinessTransfer:               idcodec.Transfer,
	BusinessDeposit:                idcodec.Deposit,
	BusinessSolGasFee:              idcodec.Deposit,
	BusinessBaseGasFee:             idcodec.Deposit,
	BusinessBaseDepositGasFee:      idcodec.Deposit,
	BusinessTONDepositGasFee:       idcodec.Deposit,
	BusinessReward:                 idcodec.RewardGrant,
	BusinessWithdrawal:             idcodec.Withdrawal,
	BusinessWithdrawalFee:          idcodec.Withdrawal,
	BusinessTONShortfallFee:        idcodec.Payment,
	BusinessBaseShortfallFee:       idcodec.Payment,
	BusinessSolShortfallFee:        idcodec.Payment,
	BusinessCombinedTONReturn:      idcodec.Payment,
	BusinessCombinedTONPrincipal:   idcodec.Payment,
	BusinessCombinedBaseReturn:     idcodec.Payment,
	BusinessCombinedBasePrincipal:  idcodec.Payment,
	BusinessCombinedReturnATA:      idcodec.Payment,
	BusinessCombinedSolReturn:      idcodec.Payment,
	BusinessCombinedSolPrincipal:   idcodec.Payment,
	BusinessCombinedSolFailure:     idcodec.Payment,
	BusinessPayment:                idcodec.Payment,
	BusinessTONMerchantChange:      idcodec.Payment,
	BusinessTONMerchantFailure:     idcodec.Payment,
}

func (b BusinessType) IDKind() (idcodec.Kind, bool) {
	kind, ok := businessIDKinds[b]
	return kind, ok
}

type Action string

const ActionPost Action = "post"

// System accounts have no spendable user balance. Their debit/credit entries
// represent the specified expense, issuance or clearing, not proof of receipt.
type SystemCode string

const (
	SystemMerchantPayable  SystemCode = "merchant_payable"
	SystemRewardTransit    SystemCode = "reward_transit"
	SystemPointConsumption SystemCode = "point_consumption"
	SystemUSDClearing      SystemCode = "usd_clearing"
	SystemRewardExpense    SystemCode = "reward_expense"
	SystemPointIssuance    SystemCode = "point_issuance"
)

func (s SystemCode) definition() (model.Definition, bool) {
	switch s {
	case SystemUSDClearing, SystemRewardExpense, SystemRewardTransit, SystemMerchantPayable:
		return model.Lookup(model.KindUSD)
	case SystemPointIssuance, SystemPointConsumption:
		return model.Lookup(model.KindTaskPoints)
	default:
		return model.Definition{}, false
	}
}

var (
	ErrInvalidPosting      = errors.New("invalid ledger posting")
	ErrUnbalanced          = errors.New("ledger entries do not balance by unit")
	ErrAlreadyPosted       = errors.New("business action already posted")
	ErrInsufficientBalance = errors.New("insufficient available balance")
)

type Source struct {
	Type   BusinessType
	ID     int64
	Action Action
}

type Entry struct {
	UserID int64
	Kind   string
	System SystemCode
	Side   Side
	Amount decimal.Decimal
	// Only the hold commands may construct a held entry. Zero means available.
	part string
}

// Credit and Debit are positive-amount user balance changes within one posting.
// They do not write or commit independently. User liabilities are credit-normal.
func Credit(userID int64, kind string, amount decimal.Decimal) Entry {
	return Entry{UserID: userID, Kind: kind, Side: SideCredit, Amount: amount}
}
func Debit(userID int64, kind string, amount decimal.Decimal) Entry {
	return Entry{UserID: userID, Kind: kind, Side: SideDebit, Amount: amount}
}

type Posting struct {
	Source            Source
	OriginalVoucherID int64
	Entries           []Entry
}

type accountKey struct {
	userID int64
	kind   string
}

var actionCode = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

func (p Posting) validate() ([]model.Definition, error) {
	_, known := p.Source.Type.IDKind()
	if !known || p.Source.ID <= 0 || !actionCode.MatchString(string(p.Source.Action)) || p.OriginalVoucherID < 0 || len(p.Entries) < 2 {
		return nil, fmt.Errorf("%w: source, original voucher or entry count", ErrInvalidPosting)
	}
	definitions := make([]model.Definition, len(p.Entries))
	totals := make(map[string]decimal.Decimal)
	for i, line := range p.Entries {
		var definition model.Definition
		var ok bool
		if line.System != "" {
			definition, ok = line.System.definition()
			ok = ok && line.UserID == 0 && line.Kind == ""
		} else {
			definition, ok = model.Lookup(line.Kind)
			ok = ok && line.UserID > 0
		}
		if (line.part != "" && line.part != model.BalanceHeld) || (line.part == model.BalanceHeld && (!definition.AllowHeld || line.System != "")) {
			return nil, fmt.Errorf("%w: entry %d balance part", ErrInvalidPosting, i+1)
		}
		if !ok || (line.Side != SideCredit && line.Side != SideDebit) || !line.Amount.IsPositive() {
			return nil, fmt.Errorf("%w: entry %d target, side or amount", ErrInvalidPosting, i+1)
		}
		if err := definition.ValidateBalances(line.Amount, decimal.Zero); err != nil {
			return nil, fmt.Errorf("%w: entry %d: %v", ErrInvalidPosting, i+1, err)
		}
		definitions[i] = definition
		amount := line.Amount
		if line.Side == SideDebit {
			amount = amount.Neg()
		}
		totals[definition.Unit] = totals[definition.Unit].Add(amount)
	}
	for unit, amount := range totals {
		if !amount.IsZero() {
			return nil, fmt.Errorf("%w: unit %s difference %s", ErrUnbalanced, unit, amount)
		}
	}
	return definitions, nil
}

// Post appends a complete balanced voucher using the business transaction.
// The caller MUST propagate every error to TransactCtx. In particular, duplicate
// posting is an error, not permission to commit other writes or replay a result.
// The business owns authorization, source existence, request deduplication and
// recovery after an indeterminate commit. No public write endpoint calls Post.
func (s *Service) Post(ctx context.Context, session sqlx.Session, p Posting) (int64, error) {
	if p.Source.Action == ActionHold || p.Source.Action == ActionConsume || p.Source.Action == ActionRelease {
		return 0, fmt.Errorf("%w: reserved hold action", ErrInvalidPosting)
	}
	for _, line := range p.Entries {
		if line.part != "" {
			return 0, fmt.Errorf("%w: held entries require a hold command", ErrInvalidPosting)
		}
	}
	return s.post(ctx, session, p)
}

func (s *Service) post(ctx context.Context, session sqlx.Session, p Posting) (voucherID int64, err error) {
	defer func() { err = classifyWriteError(err) }()
	if err := transaction.RequireSession(ctx, session); err != nil {
		return 0, err
	}
	definitions, err := p.validate()
	if err != nil {
		return 0, err
	}
	conn := sqlx.NewSqlConnFromSession(session)
	vouchers := model.NewLedgerVoucherModel(conn)
	result, err := vouchers.Insert(ctx, &model.LedgerVoucher{
		BusinessType: string(p.Source.Type), BusinessId: p.Source.ID, Action: string(p.Source.Action),
		OriginalVoucherId: sql.NullInt64{Int64: p.OriginalVoucherID, Valid: p.OriginalVoucherID != 0},
	})
	if err != nil {
		var duplicate *driver.MySQLError
		if errors.As(err, &duplicate) && duplicate.Number == 1062 {
			return 0, fmt.Errorf("%w: %+v: %w", ErrAlreadyPosted, p.Source, err)
		}
		return 0, fmt.Errorf("insert voucher %+v: %w", p.Source, err)
	}
	voucherID, err = result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("voucher id: %w", err)
	}
	if p.OriginalVoucherID == voucherID {
		return 0, fmt.Errorf("%w: voucher %d cannot reference itself", ErrInvalidPosting, voucherID)
	}
	// Preparation is also a write/lock, so both preparation and locking follow
	// the same order. Credit targets alone may create a missing zero account.
	credits := make(map[accountKey]bool)
	for _, line := range p.Entries {
		if line.System != "" {
			continue
		}
		key := accountKey{line.UserID, line.Kind}
		credits[key] = credits[key] || line.Side == SideCredit
	}
	keys := make([]accountKey, 0, len(credits))
	for key := range credits {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b accountKey) int {
		if n := cmp.Compare(a.userID, b.userID); n != 0 {
			return n
		}
		return cmp.Compare(a.kind, b.kind)
	})
	accounts := model.NewUserAccountModel(conn)
	locked := make(map[accountKey]*model.UserAccount, len(keys))
	for _, key := range keys {
		if credits[key] {
			if err := accounts.PrepareCredit(ctx, key.userID, key.kind); err != nil {
				return 0, fmt.Errorf("prepare account %+v: %w", key, err)
			}
		}
		row, err := accounts.FindForUpdate(ctx, key.userID, key.kind)
		if errors.Is(err, model.ErrNotFound) {
			return 0, fmt.Errorf("%w: account %+v missing", ErrInsufficientBalance, key)
		}
		if err != nil {
			return 0, fmt.Errorf("lock account %+v: %w", key, err)
		}
		definition, _ := model.Lookup(key.kind)
		if err := definition.ValidateBalances(row.Balance, row.HeldBalance); err != nil {
			return 0, fmt.Errorf("stored account %d: %w", row.Id, err)
		}
		locked[key] = row
	}
	entries := make([]*model.LedgerEntry, len(p.Entries))
	for i, line := range p.Entries {
		entry := &model.LedgerEntry{VoucherId: voucherID, LineNo: int64(i + 1), SystemCode: string(line.System), Unit: definitions[i].Unit, Side: string(line.Side), Amount: line.Amount}
		if line.System == "" {
			row := locked[accountKey{line.UserID, line.Kind}]
			value := &row.Balance
			entry.BalancePart = model.BalanceAvailable
			if line.part == model.BalanceHeld {
				value = &row.HeldBalance
				entry.BalancePart = model.BalanceHeld
			}
			if line.Side == SideDebit {
				if value.LessThan(line.Amount) {
					return 0, fmt.Errorf("%w: account %d %s %s, requested %s", ErrInsufficientBalance, row.Id, entry.BalancePart, value, line.Amount)
				}
				*value = value.Sub(line.Amount)
			} else {
				*value = value.Add(line.Amount)
			}
			if err := definitions[i].ValidateBalances(row.Balance, row.HeldBalance); err != nil {
				return 0, fmt.Errorf("%w: account %d: %v", ErrInvalidPosting, row.Id, err)
			}
			entry.AccountId = sql.NullInt64{Int64: row.Id, Valid: true}
			entry.BalanceAfter = decimal.NullDecimal{Decimal: *value, Valid: true}
		}
		entries[i] = entry
	}
	for _, key := range keys {
		row := locked[key]
		if err := accounts.SetBalances(ctx, row.Id, row.Balance, row.HeldBalance); err != nil {
			return 0, fmt.Errorf("update account %d: %w", row.Id, err)
		}
	}
	lines := model.NewLedgerEntryModel(conn)
	for _, entry := range entries {
		if _, err := lines.Insert(ctx, entry); err != nil {
			return 0, fmt.Errorf("voucher %d line %d: %w", voucherID, entry.LineNo, err)
		}
	}
	return voucherID, nil
}
