package backoffice

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	WalletWithdrawal = "withdrawal"
	WalletSettlement = "settlement"
	WalletCollection = "collection"
	WalletSponsor    = "sponsor"
	WalletRegistered = "registered"

	TreasuryNoWallet     = "no_wallet"
	TreasuryNoBalance    = "no_balance"
	TreasuryUnknownAsset = "unknown_asset"
	TreasuryOutside      = "other_sender"
	TreasuryUnresolved   = "in_flight"
	TreasuryConflict     = "receipt_conflict"
	TreasuryChanged      = "changed"
	TreasuryDeficit      = "deficit"
	TreasuryPageSize     = 5
)

type TreasuryReader interface {
	Catalog() []chainassets.Network
	TreasuryBalances(context.Context, string, []string) ([]chainassets.Result, error)
}

type TreasuryAddress struct{ Address, Role, Network string }
type TreasuryWallet struct {
	Address  string
	Roles    []string
	Balances []chainassets.Balance
}

func (w TreasuryWallet) payout() bool {
	return slices.Contains(w.Roles, WalletWithdrawal) || slices.Contains(w.Roles, WalletSettlement)
}

type TreasuryAsset struct {
	AssetID                                                      string
	PayoutBalance, Headroom                                      string
	Pending, Reserved, InFlight, InternalInFlight, RefundOverlap decimal.Decimal
	PendingCount                                                 int64
	Issues                                                       []string
	decimals                                                     int
	balance                                                      decimal.Decimal
}
type TreasuryReport struct {
	Network            string
	EndpointConfigured bool
	AsOf               time.Time
	RegisteredCount    int64
	HasMore            bool
	Wallets            []TreasuryWallet
	Assets             []TreasuryAsset
}

func (a *TreasuryAsset) issue(code string) {
	if !slices.Contains(a.Issues, code) {
		a.Issues = append(a.Issues, code)
	}
}

type treasuryBook struct {
	network chainassets.Network
	assets  map[string]*TreasuryAsset
	sources map[string]bool
	payouts map[int64]treasuryPayout
}

func newTreasuryBook(n chainassets.Network) *treasuryBook {
	b := &treasuryBook{network: n, assets: map[string]*TreasuryAsset{}, sources: map[string]bool{}, payouts: map[int64]treasuryPayout{}}
	for _, a := range n.Assets {
		b.assets[a.ID] = &TreasuryAsset{AssetID: a.ID, decimals: a.Decimals, Issues: []string{}}
	}
	return b
}

// A retired test token must not disappear or be merged into its replacement.
func (b *treasuryBook) asset(id string, decimals int) *TreasuryAsset {
	a := b.assets[id]
	if a == nil {
		a = &TreasuryAsset{AssetID: id, decimals: decimals, Issues: []string{TreasuryUnknownAsset}}
		b.assets[id] = a
	}
	return a
}

func (b *treasuryBook) addWallet(w TreasuryWallet) {
	if !w.payout() {
		return
	}
	b.sources[w.Address] = true
	for _, a := range b.assets {
		ok := false
		for _, v := range w.Balances {
			if v.AssetID != a.AssetID || v.Status != chainassets.StatusOK {
				continue
			}
			qty, err := decimal.NewFromString(v.Quantity)
			if err == nil && !qty.IsNegative() && qty.Shift(int32(a.decimals)).IsInteger() {
				a.balance = a.balance.Add(qty)
				ok = true
			}
			break
		}
		if !ok {
			a.issue(TreasuryNoBalance)
		}
	}
}

func (b *treasuryBook) addPayout(p treasuryPayout) {
	// The only historical assets outside the active catalog are six-place
	// test stablecoins. Other assets always have a fixed catalog identity.
	a := b.asset(p.AssetID, treasuryTokenDecimals)
	if p.Changed {
		a.issue(TreasuryChanged)
	}
	if p.Final {
		return
	}
	qty := p.Atoms.Shift(-int32(a.decimals))
	if (b.network.ID == chainassets.SolanaDevnet || b.network.ID == chainassets.BaseSepolia || b.network.ID == chainassets.TRONNile) && strings.HasPrefix(p.RequestKey, chainreceipt.TreasuryMovePrefix) {
		// A sweep can start outside the payout pool. Neither endpoint can
		// contribute a reliable net figure until settlement.
		a.InternalInFlight = a.InternalInFlight.Add(qty)
		a.issue(TreasuryUnresolved)
		return
	}
	sender, err := b.network.NormalizeOwner(p.Sender)
	if err != nil || !b.sources[sender] {
		a.issue(TreasuryOutside)
	}
	a.Reserved = a.Reserved.Add(qty)
	if p.State != chainsend.Prepared {
		a.InFlight = a.InFlight.Add(qty)
		// The RPC balance may already reflect a broadcast that is not yet
		// confirmed locally. Do not subtract its principal twice.
		a.issue(TreasuryUnresolved)
	}
	b.payouts[p.ID] = p
}

func (b *treasuryBook) addReceipt(r receiptFacts) {
	l := r.reconcile()
	if len(l.Issues) == 0 && l.Amounts.Pending.IsZero() {
		return
	}
	a := b.asset(r.AssetID, int(r.Decimals))
	if len(l.Issues) > 0 || int(r.Decimals) != a.decimals {
		a.issue(TreasuryConflict)
	}
	if !l.Amounts.Pending.IsPositive() {
		return
	}
	a.PendingCount++
	a.Pending = a.Pending.Add(l.Amounts.Pending.Shift(-int32(r.Decimals)))
	if r.PayoutID == 0 || r.Recovery == chainsend.RecoveryFailed {
		return
	}
	p, ok := b.payouts[r.PayoutID]
	if !ok || !r.PayoutOK || p.AssetID != r.AssetID || !p.Atoms.Equal(r.Sent) || !r.Sent.IsPositive() || r.Sent.GreaterThan(l.Amounts.Pending) {
		a.issue(TreasuryConflict)
		return
	}
	// Only the exact original-wallet return overlaps the pending receipt.
	// A second claim on this payout must block the estimate.
	delete(b.payouts, r.PayoutID)
	a.RefundOverlap = a.RefundOverlap.Add(r.Sent.Shift(-int32(r.Decimals)))
}

func (b *treasuryBook) totals() []TreasuryAsset {
	out := make([]TreasuryAsset, 0, len(b.assets))
	for _, a := range b.assets {
		if len(b.sources) == 0 {
			a.issue(TreasuryNoWallet)
		}
		if len(b.sources) > 0 && !slices.Contains(a.Issues, TreasuryNoBalance) && !slices.Contains(a.Issues, TreasuryUnknownAsset) {
			a.PayoutBalance = a.balance.String()
		}
		if len(a.Issues) == 0 {
			net := a.balance.Sub(a.Pending).Sub(a.Reserved).Add(a.RefundOverlap)
			a.Headroom = net.String()
			if net.IsNegative() {
				a.issue(TreasuryDeficit)
			}
		}
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AssetID < out[j].AssetID })
	return out
}

// Only server configuration and registered collection addresses can select
// wallets. The page bounds RPC work without changing the payout pool.
func (s *Service) AdminTreasury(ctx context.Context, actor Actor, network string, page int64, configured []TreasuryAddress, reader TreasuryReader) (TreasuryReport, error) {
	var out TreasuryReport
	if err := s.authorizeReconciliation(ctx, actor, page); err != nil {
		return out, err
	}
	var n chainassets.Network
	for _, v := range reader.Catalog() {
		if v.ID == network && v.Testnet {
			n = v
			break
		}
	}
	if n.ID == "" || treasuryPayoutSQL[network] == "" {
		return out, apperror.New(apperror.InvalidArgument, nil)
	}
	out.Network, out.EndpointConfigured = n.ID, n.Enabled
	positions := make(map[string]int)
	var owners []string
	add := func(raw, role string) error {
		owner, err := n.NormalizeOwner(raw)
		if err != nil {
			return fmt.Errorf("treasury %s %s %q: %w", network, role, raw, err)
		}
		pos, exists := positions[owner]
		if !exists {
			pos = len(owners)
			positions[owner] = pos
			owners = append(owners, owner)
			out.Wallets = append(out.Wallets, TreasuryWallet{Address: owner})
		}
		w := &out.Wallets[pos]
		if !slices.Contains(w.Roles, role) {
			w.Roles = append(w.Roles, role)
		}
		return nil
	}
	for _, v := range configured {
		if v.Address != "" {
			if err := add(v.Address, v.Role); err != nil {
				return TreasuryReport{}, err
			}
		}
	}

	var clock struct {
		Now time.Time `db:"now_utc"`
	}
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if err := tx.QueryRowCtx(ctx, &clock, "SELECT UTC_TIMESTAMP(6) AS now_utc"); err != nil {
			return err
		}
		if err := tx.QueryRowCtx(ctx, &out.RegisteredCount, "SELECT COUNT(*) FROM chain_receive_address WHERE network=?", network); err != nil {
			return err
		}
		var registered []string
		if err := tx.QueryRowsCtx(ctx, &registered, "SELECT owner FROM chain_receive_address WHERE network=? ORDER BY id LIMIT ? OFFSET ?", network, TreasuryPageSize, (page-1)*TreasuryPageSize); err != nil {
			return err
		}
		for _, a := range registered {
			if err := add(a, WalletRegistered); err != nil {
				return err
			}
		}
		out.HasMore = page*TreasuryPageSize < out.RegisteredCount
		return nil
	})
	if err != nil {
		return TreasuryReport{}, err
	}
	// Never keep a SQL transaction open across RPC calls.
	if n.Enabled && len(owners) > 0 {
		results, err := reader.TreasuryBalances(ctx, n.ID, owners)
		if err != nil {
			return TreasuryReport{}, err
		}
		for _, r := range results {
			if i, ok := positions[r.Address]; ok && r.Network == n.ID {
				out.Wallets[i].Balances = r.Items
			}
		}
	}
	book := newTreasuryBook(n)
	for _, w := range out.Wallets {
		book.addWallet(w)
	}
	started := clock.Now
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if err := tx.QueryRowCtx(ctx, &clock, "SELECT UTC_TIMESTAMP(6) AS now_utc"); err != nil {
			return err
		}
		return book.readObligations(ctx, tx, started)
	})
	if err != nil {
		return TreasuryReport{}, err
	}
	out.AsOf = clock.Now
	out.Assets = book.totals()
	return out, nil
}
