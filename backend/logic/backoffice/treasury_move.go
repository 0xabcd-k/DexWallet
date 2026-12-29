package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/go-sql-driver/mysql"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	TreasuryMoveRealm     Realm = "treasury_move"
	MoveSweep                   = "sweep"
	MoveRebalance               = "rebalance"
	MoveActive                  = "active"
	MovePending                 = "pending"
	MoveApproved                = "approved"
	MoveRejected                = "rejected"
	MoveSending                 = "sending"
	MoveDelivered               = "delivered"
	MoveFailed                  = "failed"
	MoveCancelled               = "cancelled"
	MoveApprove                 = "approve"
	MoveReject                  = "reject"
	MoveCancel                  = "cancel"
	actionApplyMove             = "treasury_move_apply"
	tonScale                    = 9
	solScale                    = 9
	ethScale                    = 18
	treasuryTokenDecimals       = 6
)

type MoveRequest struct {
	RequestKey, Purpose, Sender, Recipient, AssetID, Quantity, Reason string
}

type TreasuryMove = model.TreasuryMove

type MoveEstimator interface {
	chainassets.TONMoveEstimator
	Catalog() []chainassets.Network
	NileTreasuryFees(ctx context.Context, asset, sender, recipient, atoms string, limit int64) (chainassets.NileTreasuryCost, error)
	BaseTreasuryBudget(ctx context.Context, asset, from, to string, amount *big.Int, reviewedWei string) (string, error)
	TreasuryMoveFees(ctx context.Context, asset, sender, recipient, atoms string) (fee, funding int64, err error)
}

var moveRequestKey = regexp.MustCompile("^[0-9a-f]{64}$")
var moveAmount = regexp.MustCompile(`^(0|[1-9][0-9]{0,19})(\.[0-9]{1,18})?$`)

func moveDecimals(asset string) int32 {
	if asset == chainassets.BaseSepoliaETH {
		return ethScale
	}
	if asset == chainassets.TONTestnetNative {
		return tonScale
	}
	if asset == chainassets.SolanaDevnetSOL {
		return solScale
	}
	return treasuryTokenDecimals
}

func MoveQuantity(r TreasuryMove) (string, error) {
	n, err := decimal.NewFromString(r.AmountAtoms)
	if err != nil {
		return "", err
	}
	return n.Shift(-moveDecimals(r.AssetId)).String(), nil
}

func MoveSOL(lamports int64) string { return decimal.New(lamports, -solScale).String() }

func MoveETH(wei string) (string, error) {
	v, err := baseSurplusAmount(wei)
	if err != nil {
		return "", err
	}
	return decimal.NewFromBigInt(v, -ethScale).String(), nil
}

func (q MoveRequest) proposal(admin int64) (TreasuryMove, error) {
	q.Reason = strings.TrimSpace(q.Reason)
	if !moveRequestKey.MatchString(q.RequestKey) || !reasonOK(q.Reason) || !moveAmount.MatchString(q.Quantity) ||
		(q.Purpose != MoveSweep && q.Purpose != MoveRebalance) || q.Sender == q.Recipient {
		return TreasuryMove{}, apperror.New(apperror.InvalidArgument, nil)
	}
	network := chainassets.SolanaDevnet
	if chainassets.IsBaseWithdrawalAsset(q.AssetID) {
		network = chainassets.BaseSepolia
		if chainassets.CheckBaseWithdrawalTreasury(q.Sender) != nil || chainassets.CheckBaseWithdrawalTreasury(q.Recipient) != nil {
			return TreasuryMove{}, apperror.New(apperror.InvalidArgument, nil)
		}
		q.Sender, q.Recipient = strings.ToLower(q.Sender), strings.ToLower(q.Recipient)
		if q.Sender == q.Recipient {
			return TreasuryMove{}, apperror.New(apperror.InvalidArgument, nil)
		}
	} else if chainassets.IsTONWithdrawalAsset(q.AssetID) {
		network = chainassets.TONTestnet
		n := chainassets.Network{ID: network, Family: chainassets.TON, Testnet: true}
		from, e := n.NormalizeOwner(q.Sender)
		to, err := n.NormalizeOwner(q.Recipient)
		if e != nil || err != nil || from == to {
			return TreasuryMove{}, apperror.New(apperror.InvalidArgument, nil)
		}
		q.Sender, q.Recipient = from, to
	} else if chainassets.IsNileWithdrawalAsset(q.AssetID) {
		network = chainassets.TRONNile
		_, fromErr := tronnative.AddressBytes(q.Sender)
		_, toErr := tronnative.AddressBytes(q.Recipient)
		if fromErr != nil || toErr != nil {
			return TreasuryMove{}, apperror.New(apperror.InvalidArgument, nil)
		}
	} else if _, fraction, _ := strings.Cut(q.Quantity, "."); len(fraction) > solScale {
		return TreasuryMove{}, apperror.New(apperror.InvalidArgument, nil)
	}
	value, err := decimal.NewFromString(q.Quantity)
	atoms := value.Shift(moveDecimals(q.AssetID))
	if err != nil || !atoms.IsPositive() || !atoms.IsInteger() || ((network == chainassets.TONTestnet || q.AssetID == chainassets.TRONNileTRX) && !atoms.BigInt().IsInt64()) || (network == chainassets.SolanaDevnet && !atoms.BigInt().IsUint64()) {
		return TreasuryMove{}, apperror.New(apperror.InvalidArgument, err)
	}
	return TreasuryMove{ApplicantId: admin, RequestKey: q.RequestKey, Network: network,
		Sender: q.Sender, ActiveSender: sql.NullString{String: q.Sender, Valid: true}, Recipient: q.Recipient,
		AssetId: q.AssetID, AmountAtoms: atoms.String(), Purpose: q.Purpose, Reason: q.Reason, State: MovePending}, nil
}

// Classify by current server roles, never by the label supplied by the client.
// A registered payout wallet cannot use its collection role to bypass B06.
func (m *store) checkMoveRoute(ctx context.Context, r TreasuryMove, wallets []TreasuryAddress) error {
	var payoutSource, payoutTarget, collection bool
	for _, w := range wallets {
		if w.Address == "" || (w.Network != "" && w.Network != r.Network) {
			continue
		}
		if r.Network == chainassets.TONTestnet {
			n := chainassets.Network{ID: r.Network, Family: chainassets.TON, Testnet: true}
			addr, e := n.NormalizeOwner(w.Address)
			if e != nil {
				continue
			}
			w.Address = addr
		} else if r.Network == chainassets.BaseSepolia {
			addr, e := chainassets.NormalizeBaseAddress(w.Address)
			if e != nil {
				continue
			}
			w.Address = addr
		}
		switch w.Role {
		case WalletWithdrawal, WalletSettlement:
			payoutSource = payoutSource || w.Address == r.Sender
			payoutTarget = payoutTarget || w.Address == r.Recipient
		case WalletCollection:
			collection = collection || w.Address == r.Sender
		}
	}
	if !payoutTarget || r.Sender == r.Recipient || (r.Purpose == MoveRebalance) != payoutSource {
		return apperror.New(apperror.InvalidArgument, errors.New("invalid treasury route"))
	}
	if !payoutSource && !collection {
		var registered bool
		if err := m.conn.QueryRowCtx(ctx, &registered, "SELECT EXISTS(SELECT 1 FROM chain_receive_address WHERE network=? AND owner=?)", r.Network, r.Sender); err != nil {
			return err
		}
		if !registered {
			return apperror.New(apperror.InvalidArgument, errors.New("unknown collection address"))
		}
	}
	// Token payouts consume native gas too. An open payout blocks the entire source.
	var busy bool
	query, confirmed, failed := `SELECT EXISTS(SELECT 1 FROM solana_payout WHERE sender=? AND state NOT IN (?,?) AND recovery_state NOT IN (?,?))`, chainsend.SolanaConfirmed, chainsend.SolanaFailed
	if r.Network == chainassets.BaseSepolia {
		query, confirmed, failed = `SELECT EXISTS(SELECT 1 FROM base_payout WHERE sender=? AND state NOT IN (?,?) AND recovery_state NOT IN (?,?))`, chainsend.BaseConfirmed, chainsend.BaseFailed
	} else if r.Network == chainassets.TRONNile {
		query, confirmed, failed = `SELECT EXISTS(SELECT 1 FROM tron_payout WHERE network='`+chainassets.TRONNile+`' AND sender=? AND state NOT IN (?,?) AND recovery_state NOT IN (?,?))`, chainsend.TRONConfirmed, chainsend.TRONFailed
	}
	var err error
	if r.Network == chainassets.TONTestnet {
		err = m.conn.QueryRowCtx(ctx, &busy, "SELECT EXISTS(SELECT 1 FROM chain_send_intent WHERE network=? AND sender=? AND recovery_state NOT IN (?,?))", r.Network, r.Sender, chainsend.RecoveryConfirmed, chainsend.RecoveryFailed)
	} else {
		err = m.conn.QueryRowCtx(ctx, &busy, query, r.Sender, confirmed, failed, chainsend.RecoveryConfirmed, chainsend.RecoveryFailed)
	}
	if err != nil {
		return err
	}
	if busy {
		return apperror.New(apperror.Conflict, errors.New("source has an outstanding payout"))
	}
	return nil
}

func (s *Service) estimateMove(ctx context.Context, r *TreasuryMove, wallets []TreasuryAddress, node MoveEstimator) error {
	if err := s.store.checkMoveRoute(ctx, *r, wallets); err != nil {
		return err
	}
	for _, network := range node.Catalog() {
		if network.ID != r.Network || !network.Testnet || !network.Enabled {
			continue
		}
		for _, asset := range network.Assets {
			if asset.ID != r.AssetId {
				continue
			}
			if r.Network == chainassets.BaseSepolia {
				n, e := baseSurplusAmount(r.AmountAtoms)
				if e != nil {
					return e
				}
				budget, e := node.BaseTreasuryBudget(ctx, r.AssetId, r.Sender, r.Recipient, n, r.FeeWei)
				if errors.Is(e, chainassets.ErrBaseWithdrawalTermsChanged) {
					return apperror.New(apperror.Conflict, e)
				}
				if e != nil {
					var business *apperror.Error
					if errors.As(e, &business) {
						return e
					}
					return apperror.New(apperror.ServiceUnavailable, e)
				}
				v, e := baseSurplusAmount(budget)
				if e != nil || v.Sign() <= 0 {
					return apperror.New(apperror.ServiceUnavailable, errors.New("invalid Base fee budget"))
				}
				r.FeeWei = budget
				return nil
			}
			if r.Network == chainassets.TONTestnet {
				_, err := s.tonMovePlan(ctx, r, node)
				return err
			}
			if r.Network == chainassets.TRONNile {
				return s.estimateNileMove(ctx, r, node)
			}
			fee, funding, err := node.TreasuryMoveFees(ctx, r.AssetId, r.Sender, r.Recipient, r.AmountAtoms)
			if err != nil {
				return err
			}
			if fee <= 0 || funding < 0 || (r.AssetId == chainassets.SolanaDevnetSOL && funding != 0) {
				return apperror.New(apperror.ServiceUnavailable, errors.New("invalid Devnet network costs"))
			}
			r.FeeLamports, r.FundingLamports = fee, funding
			return nil
		}
		return apperror.New(apperror.InvalidArgument, errors.New("unsupported transfer asset"))
	}
	return apperror.New(apperror.ServiceUnavailable, errors.New("transfer network disabled"))
}

func (s *Service) estimateNileMove(ctx context.Context, r *TreasuryMove, node MoveEstimator) error {
	limit := s.nileTreasuryUSDTEnergyLimitSun
	if r.AssetId == chainassets.NileWithdrawalUSDT {
		if limit <= 0 {
			return apperror.New(apperror.ServiceUnavailable, errors.New("Nile treasury Energy limit not configured"))
		}
		if r.EnergyLimitSun > limit {
			return apperror.New(apperror.Conflict, chainassets.ErrNileWithdrawalTermsChanged)
		}
		if r.EnergyLimitSun > 0 {
			limit = r.EnergyLimitSun
		}
	}
	cost, e := node.NileTreasuryFees(ctx, r.AssetId, r.Sender, r.Recipient, r.AmountAtoms, limit)
	if e != nil {
		return e
	}
	// Recheck the approved ceiling without replacing the estimate seen by the reviewer.
	if r.FeeCapSun > 0 {
		activationChanged := cost.ActivationSun > 0 && cost.ActivationSun != r.ActivationFeeSun
		newPremium := cost.ExtraSun > 0 && r.FirstReceiptFeeSun == 0
		if cost.BudgetSun > r.FeeCapSun || activationChanged || newPremium {
			return apperror.New(apperror.Conflict, chainassets.ErrNileWithdrawalTermsChanged)
		}
		return nil
	}
	r.FeeCapSun, r.EstimatedFeeSun, r.ActivationFeeSun = cost.BudgetSun, cost.EstimatedSun, cost.ActivationSun
	r.EnergyLimitSun, r.FirstReceiptFeeSun = cost.EnergyLimitSun, cost.ExtraSun
	return nil
}

func (s *Service) authorizeMove(ctx context.Context, a Actor) error {
	if !s.localPaymentsEnabled || a.Realm != Admin {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	_, err := s.check(ctx, s.store, a, true, false)
	return err
}

func (s *Service) ApplyTreasuryMove(ctx context.Context, a Actor, q MoveRequest, wallets []TreasuryAddress, node MoveEstimator) (TreasuryMove, error) {
	if err := s.authorizeMove(ctx, a); err != nil {
		return TreasuryMove{}, err
	}
	r, err := q.proposal(a.ID)
	if err != nil {
		return TreasuryMove{}, err
	}
	find := func() (TreasuryMove, error) {
		prev, err := model.NewTreasuryMoveModel(s.store.conn).FindOneByApplicantIdRequestKey(ctx, a.ID, r.RequestKey)
		if err != nil {
			return TreasuryMove{}, err
		}
		if prev.Sender != r.Sender || prev.Recipient != r.Recipient || prev.AssetId != r.AssetId || prev.AmountAtoms != r.AmountAtoms || prev.Purpose != r.Purpose || prev.Reason != r.Reason {
			return TreasuryMove{}, apperror.New(apperror.Conflict, errors.New("move request changed"))
		}
		return *prev, nil
	}
	if prev, e := find(); !errors.Is(e, model.ErrNotFound) {
		return prev, e
	}
	err = s.estimateMove(ctx, &r, wallets, node)
	if err != nil {
		return TreasuryMove{}, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := s.check(ctx, m, a, true, true); e != nil {
			return e
		}
		if e := m.checkMoveRoute(ctx, r, wallets); e != nil {
			return e
		}
		result, e := model.NewTreasuryMoveModel(m.conn).Insert(ctx, &r)
		if e != nil {
			return e
		}
		r.Id, e = result.LastInsertId()
		if e != nil {
			return e
		}
		summary := fmt.Sprintf("%s %s %s -> %s %s atoms=%s lamports=%d funding=%d wei=%s cap_sun=%d energy_limit_sun=%d cap_nano=%d funding_nano=%d", r.State, r.Purpose, r.Sender, r.Recipient, r.AssetId, r.AmountAtoms, r.FeeLamports, r.FundingLamports, r.FeeWei, r.FeeCapSun, r.EnergyLimitSun, r.FeeCapNano, r.EstimatedFundingNano)
		return s.audit(ctx, m, a, actionApplyMove, TreasuryMoveRealm, &Account{Id: r.Id}, "", summary, r.Reason, ResultSuccess)
	})
	var dup *mysql.MySQLError
	if errors.As(err, &dup) && dup.Number == 1062 {
		if prev, e := find(); !errors.Is(e, model.ErrNotFound) {
			return prev, e
		}
		err = apperror.New(apperror.Conflict, errors.New("source already has an active transfer request"))
	}
	if err != nil {
		return TreasuryMove{}, s.failure(ctx, a, actionApplyMove, TreasuryMoveRealm, nil, r.Reason, err)
	}
	return find()
}

func (s *Service) AdminTreasuryMoves(ctx context.Context, a Actor, network, scope string, page int64) (items []TreasuryMove, more, enabled bool, err error) {
	if err = s.authorizeReconciliation(ctx, a, page); err != nil {
		return
	}
	if network != chainassets.SolanaDevnet && network != chainassets.BaseSepolia && network != chainassets.TRONNile && network != chainassets.TONTestnet {
		return nil, false, false, apperror.New(apperror.InvalidArgument, nil)
	}
	query := "SELECT * FROM treasury_move WHERE network=?"
	switch scope {
	case MoveActive:
		query += " AND active_sender IS NOT NULL"
	case ReconcileAll:
	default:
		err = apperror.New(apperror.InvalidArgument, nil)
		return
	}
	err = s.store.conn.QueryRowsCtx(ctx, &items, query+" ORDER BY id DESC LIMIT ? OFFSET ?", network, PageSize+1, (page-1)*PageSize)
	if len(items) > PageSize {
		items = items[:PageSize]
		more = true
	}
	return items, more, s.localPaymentsEnabled, err
}
