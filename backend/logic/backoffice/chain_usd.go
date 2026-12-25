package backoffice

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/shopspring/decimal"
)

const (
	ChainUSDDeposit  = "deposit"
	ChainUSDMerchant = "merchant"

	CreditReceiptMismatch = "receipt"
	CreditQuoteMismatch   = "quote"
	CreditOrderMismatch   = "order"
	CreditBalanceMismatch = "balance"
	CreditMissing         = "missing"
	CreditDuplicate       = "duplicate"
	CreditWrongLink       = "link"
	CreditWrongAmount     = "amount"
	CreditWrongEntries    = "entries"
	CreditOrphan          = "orphan"
)

type ChainUSDLine struct {
	Kind, Network, AssetID, QuoteIdx, Transaction, Quantity   string
	OrderIdx, OrderNo, UserIdx, MerchantIdx                   string
	ChainUSD, BalanceUSD, ExpectedUSD, RecordedUSD, PostedUSD string
	VoucherIdx, LinkedVoucherIdx                              string
	Observed                                                  bool
	Issues                                                    []string
}

type ChainUSDReport struct {
	AsOf                                  time.Time
	Deposits, Payments, IssueCount, Count int64
	HasMore                               bool
	Items                                 []ChainUSDLine
}

type creditLeg struct {
	deposit.CreditCosts
	ID          int64               `db:"id"`
	QuoteIdx    string              `db:"quote_idx"`
	Linked      int64               `db:"linked"`
	Shared      bool                `db:"shared"`
	Recorded    decimal.NullDecimal `db:"recorded"`
	Signature   string              `db:"signature"`
	Finalized   bool                `db:"finalized"`
	AssetID     string              `db:"asset_id"`
	OrderIdx    string              `db:"order_idx"`
	Verified    bool                `db:"verified"`
	Payer       int64               `db:"payer"`
	Snapshot    string              `db:"snapshot"`
	OrderID     int64               `db:"order_id"`
	MerchantID  int64               `db:"merchant_id"`
	OrderNo     string              `db:"order_no"`
	OrderState  string              `db:"order_state"`
	OrderAmount decimal.Decimal     `db:"order_amount"`
	OrderPayer  int64               `db:"order_payer"`
	CombinedID  int64               `db:"combined_id"`
	Balance     decimal.Decimal     `db:"balance_usd"`
	Consumed    bool                `db:"consumed"`
	Observed    bool                `db:"observed"`
	Events      string              `db:"events"`
}

type creditEntry struct {
	ID        int64                `db:"business_id"`
	Type      account.BusinessType `db:"business_type"`
	Action    account.Action       `db:"action"`
	Voucher   int64                `db:"voucher_id"`
	Entry     int64                `db:"entry_id"`
	Unit      string               `db:"unit"`
	Side      account.Side         `db:"side"`
	Amount    decimal.Decimal      `db:"amount"`
	System    account.SystemCode   `db:"system_code"`
	Part      string               `db:"balance_part"`
	AccountID int64                `db:"account_id"`
	UserID    int64                `db:"user_id"`
	Kind      string               `db:"kind"`
}

func (l *ChainUSDLine) issue(code string) {
	if !slices.Contains(l.Issues, code) {
		l.Issues = append(l.Issues, code)
	}
}

type creditTransfer struct {
	Asset, Atoms, Sender, Recipient string
	Decimals, Assigned              int
}

func (r creditLeg) checkTransfers(l *ChainUSDLine, q chainassets.DepositPreview, atoms string) error {
	if !r.Finalized || !r.Verified || r.Signature == "" ||
		(l.Network == chainassets.SolanaDevnet && deposit.VerifySolSponsor(q, r.Signature) != nil) {
		l.issue(CreditReceiptMismatch)
	}
	// The execution verifier can finalize before the optional address listener.
	if !r.Observed {
		return nil
	}
	var transfers []creditTransfer
	if err := json.Unmarshal([]byte(r.Events), &transfers); err != nil {
		return err
	}
	sameAddress := func(a, b string) bool {
		if l.Network == chainassets.BaseSepolia {
			return strings.EqualFold(a, b)
		}
		return a == b
	}
	matches := 0
	for _, e := range transfers {
		if e.Asset != r.AssetID || e.Decimals != q.PayDecimals || e.Atoms != atoms || !sameAddress(e.Sender, q.WalletAddress) || !sameAddress(e.Recipient, q.Recipient) {
			continue
		}
		matches++
		if e.Assigned != 0 {
			l.issue(CreditDuplicate)
		}
	}
	if matches == 0 {
		l.issue(CreditReceiptMismatch)
	}
	if matches > 1 {
		l.issue(CreditDuplicate)
	}
	return nil
}

func validMerchantTerms(q chainassets.DepositPreview, network, signature string) bool {
	switch network {
	case chainassets.SolanaDevnet:
		p, err := q.MerchantSolPayment()
		if err != nil {
			return false
		}
		_, err = p.Terms.Check(q, q.FeePayer, signature)
		return err == nil
	case chainassets.BaseSepolia:
		_, err := q.MerchantBasePayment()
		return err == nil
	case chainassets.TONTestnet:
		if q.TON == nil {
			return false
		}
		if q.AssetID == chainassets.TONTestnetNative {
			_, err := q.MerchantTONPrincipal()
			return err == nil
		}
		_, err := q.MerchantTONUSDTPrincipal()
		return err == nil
	}
	return false
}

func (r creditLeg) merchantUSD(l *ChainUSDLine, q chainassets.DepositPreview) {
	if r.OrderID == 0 || q.MerchantOrderIdx != l.OrderIdx || r.OrderPayer != r.Payer || r.OrderState != OrderPaid {
		l.issue(CreditOrderMismatch)
	}
	if q.Beneficiary != nil || !validMerchantTerms(q, l.Network, r.UserSignature) {
		l.issue(CreditQuoteMismatch)
	}
	chain, e := decimal.NewFromString(q.TargetUSD)
	if e != nil || !chain.IsPositive() || chain.Exponent() < -2 {
		l.issue(CreditQuoteMismatch)
		return
	}
	l.ChainUSD = chain.StringFixed(2)
	balance := decimal.Zero
	if q.CombinedBalanceUSD != "" {
		balance, e = decimal.NewFromString(q.CombinedBalanceUSD)
		if e != nil || !balance.IsPositive() || balance.Exponent() < -2 {
			l.issue(CreditQuoteMismatch)
			return
		}
	}
	if (r.CombinedID != 0) != balance.IsPositive() || !r.Balance.Equal(balance) || r.Consumed != balance.IsPositive() {
		l.issue(CreditBalanceMismatch)
	}
	l.BalanceUSD = balance.StringFixed(2)
	total := chain.Add(balance)
	l.ExpectedUSD = total.StringFixed(2)
	if !total.Equal(r.OrderAmount) {
		l.issue(CreditOrderMismatch)
	}
}

func (s *Service) reconcileCredit(network string, r creditLeg, rows []creditEntry) (ChainUSDLine, error) {
	l := ChainUSDLine{Kind: ChainUSDDeposit, Network: network, AssetID: r.AssetID, QuoteIdx: r.QuoteIdx, OrderNo: r.OrderNo, OrderIdx: r.OrderIdx,
		Transaction: r.Signature, Observed: r.Observed, Issues: []string{}}
	var q chainassets.DepositPreview
	if err := json.Unmarshal([]byte(r.Snapshot), &q); err != nil {
		q = chainassets.DepositPreview{}
		l.issue(CreditQuoteMismatch)
	}
	l.Quantity = q.PayQuantity
	quantity, err := decimal.NewFromString(q.PayQuantity)
	if err != nil || !quantity.IsPositive() || q.PayDecimals < 0 || q.PayDecimals > 18 || quantity.Exponent() < -18 || quantity.Exponent() > 18 {
		l.issue(CreditQuoteMismatch)
		quantity = decimal.Zero
	}
	atoms := ""
	if quantity.IsPositive() {
		a := quantity.Shift(int32(q.PayDecimals))
		if a.IsInteger() {
			atoms = a.String()
		} else {
			l.issue(CreditQuoteMismatch)
		}
	}
	if r.Payer <= 0 || q.QuoteIdx != r.QuoteIdx || q.AssetID != r.AssetID || q.WalletAddress == "" || q.Recipient == "" ||
		!slices.Contains(deposit.CreditActions(network), deposit.CreditAction(r.AssetID)) ||
		(network == chainassets.SolanaDevnet && q.SolOrderIdx != r.OrderIdx) {
		l.issue(CreditQuoteMismatch)
	}
	if err := r.checkTransfers(&l, q, atoms); err != nil {
		return l, err
	}
	user := r.Payer
	action := deposit.CreditAction(r.AssetID)
	if q.MerchantOrderIdx != "" || r.OrderID != 0 {
		l.Kind = ChainUSDMerchant
		action = account.ActionPost
		if l.OrderIdx, err = s.Idx(OrderRealm, r.OrderID); err != nil {
			return l, err
		}
		if l.MerchantIdx, err = s.Idx(MerchantProfile, r.MerchantID); err != nil {
			return l, err
		}
		r.merchantUSD(&l, q)
	} else {
		if q.Beneficiary != nil {
			user = q.Beneficiary.UserID
			if user <= 0 || user == r.Payer {
				l.issue(CreditQuoteMismatch)
				user = 0
			}
		}
		net, err := r.DepositNet(q, atoms)
		if err != nil || !net.IsPositive() {
			l.issue(CreditQuoteMismatch)
		} else {
			l.ChainUSD = net.StringFixed(2)
			l.ExpectedUSD = l.ChainUSD
		}
	}
	if l.UserIdx, err = s.Idx(Product, user); err != nil {
		return l, err
	}
	if q.Beneficiary != nil && q.Beneficiary.Idx != l.UserIdx {
		l.issue(CreditQuoteMismatch)
	}
	if r.Recorded.Valid {
		l.RecordedUSD = r.Recorded.Decimal.StringFixed(2)
		// Some historical order tables store 18 places without a cents check.
		// Preserve an invalid fraction so it cannot round into a matching entry.
		if !r.Recorded.Decimal.Equal(r.Recorded.Decimal.Truncate(2)) {
			l.RecordedUSD = r.Recorded.Decimal.String()
			l.issue(CreditWrongAmount)
		} else if l.ExpectedUSD != "" && l.RecordedUSD != l.ExpectedUSD {
			l.issue(CreditWrongAmount)
		}
	}
	if l.LinkedVoucherIdx, err = s.Idx(VoucherRealm, r.Linked); err != nil {
		return l, err
	}
	voucher := l.checkEntries(rows, action, user)
	if l.VoucherIdx, err = s.Idx(VoucherRealm, voucher); err != nil {
		return l, err
	}
	if !r.Recorded.Valid || r.Linked == 0 || voucher == 0 {
		l.issue(CreditMissing)
	}
	if r.Shared {
		l.issue(CreditDuplicate)
	}
	if voucher != r.Linked {
		l.issue(CreditWrongLink)
	}
	return l, nil
}

// Verify both sides, including the exact beneficiary. Counting the credit
// entries separately catches split duplicates even if their sum is correct.
func (l *ChainUSDLine) checkEntries(rows []creditEntry, action account.Action, user int64) int64 {
	var voucher int64
	credits, debits := 0, 0
	posted, cleared := decimal.Zero, decimal.Zero
	for _, e := range rows {
		if e.Action == action {
			voucher = e.Voucher
		} else {
			l.issue(CreditWrongLink)
		}
		if e.Entry == 0 || e.Unit != am.UnitUSD || !e.Amount.IsPositive() {
			l.issue(CreditWrongEntries)
			continue
		}
		switch e.Side {
		case account.SideDebit:
			debits++
			cleared = cleared.Add(e.Amount)
			if e.System != account.SystemUSDClearing || e.AccountID != 0 {
				l.issue(CreditWrongEntries)
			}
		case account.SideCredit:
			credits++
			posted = posted.Add(e.Amount)
			if l.Kind == ChainUSDMerchant {
				if e.AccountID != 0 || e.System != account.SystemMerchantPayable {
					l.issue(CreditWrongEntries)
				}
			} else if e.AccountID == 0 || e.UserID == 0 || (user != 0 && e.UserID != user) || e.Kind != am.KindUSD || e.Part != am.BalanceAvailable || e.System != "" {
				l.issue(CreditWrongEntries)
			}
		default:
			l.issue(CreditWrongEntries)
		}
	}
	if credits > 1 || debits > 1 {
		l.issue(CreditDuplicate)
	}
	if len(rows) > 0 && (credits != 1 || debits != 1 || !posted.Equal(cleared)) {
		l.issue(CreditWrongEntries)
	}
	if credits > 0 {
		l.PostedUSD = posted.StringFixed(2)
		for _, usd := range []string{l.ExpectedUSD, l.RecordedUSD} {
			if usd != "" && !posted.Equal(decimal.RequireFromString(usd)) {
				l.issue(CreditWrongAmount)
			}
		}
	}
	return voucher
}
