package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/go-sql-driver/mysql"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	TreasuryMoveRealm Realm = "treasury_move"
	MoveSweep               = "sweep"
	MoveRebalance           = "rebalance"
	MoveActive              = "active"
	MovePending             = "pending"
	MoveApproved            = "approved"
	MoveRejected            = "rejected"
	MoveSending             = "sending"
	MoveDelivered           = "delivered"
	MoveFailed              = "failed"
	MoveCancelled           = "cancelled"
	MoveApprove             = "approve"
	MoveReject              = "reject"
	MoveCancel              = "cancel"
	actionApplyMove         = "treasury_move_apply"
	solScale                = 9
)

type MoveRequest struct {
	RequestKey, Purpose, Sender, Recipient, AssetID, Quantity, Reason string
}

type TreasuryMove = model.TreasuryMove

type MoveEstimator interface {
	Catalog() []chainassets.Network
	TreasuryMoveFees(ctx context.Context, asset, sender, recipient, atoms string) (fee, funding int64, err error)
}

var moveRequestKey = regexp.MustCompile("^[0-9a-f]{64}$")
var moveAmount = regexp.MustCompile(`^(0|[1-9][0-9]{0,19})(\.[0-9]{1,9})?$`)

func moveDecimals(asset string) int32 {
	if asset == chainassets.SolanaDevnetSOL {
		return solScale
	}
	return solanaspl.Decimals
}

func MoveQuantity(r TreasuryMove) (string, error) {
	n, err := decimal.NewFromString(r.AmountAtoms)
	if err != nil {
		return "", err
	}
	return n.Shift(-moveDecimals(r.AssetId)).String(), nil
}

func MoveSOL(lamports int64) string { return decimal.New(lamports, -solScale).String() }

func (q MoveRequest) proposal(admin int64) (TreasuryMove, error) {
	q.Reason = strings.TrimSpace(q.Reason)
	if !moveRequestKey.MatchString(q.RequestKey) || !reasonOK(q.Reason) || !moveAmount.MatchString(q.Quantity) ||
		(q.Purpose != MoveSweep && q.Purpose != MoveRebalance) || q.Sender == q.Recipient {
		return TreasuryMove{}, apperror.New(apperror.InvalidArgument, nil)
	}
	value, err := decimal.NewFromString(q.Quantity)
	atoms := value.Shift(moveDecimals(q.AssetID))
	if err != nil || !atoms.IsPositive() || !atoms.IsInteger() || !atoms.BigInt().IsUint64() {
		return TreasuryMove{}, apperror.New(apperror.InvalidArgument, err)
	}
	return TreasuryMove{ApplicantId: admin, RequestKey: q.RequestKey, Network: chainassets.SolanaDevnet,
		Sender: q.Sender, ActiveSender: sql.NullString{String: q.Sender, Valid: true}, Recipient: q.Recipient,
		AssetId: q.AssetID, AmountAtoms: atoms.String(), Purpose: q.Purpose, Reason: q.Reason, State: MovePending}, nil
}

// Classify by current server roles, never by the label supplied by the client.
// A registered payout wallet cannot use its collection role to bypass B06.
func (m *store) checkMoveRoute(ctx context.Context, r TreasuryMove, wallets []TreasuryAddress) error {
	var payoutSource, payoutTarget, collection bool
	for _, w := range wallets {
		if w.Address == "" {
			continue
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
	// A token payout also consumes SOL. Any unclosed payout blocks this source.
	var busy bool
	err := m.conn.QueryRowCtx(ctx, &busy, `SELECT EXISTS(SELECT 1 FROM solana_payout WHERE sender=? AND state NOT IN (?,?) AND recovery_state NOT IN (?,?))`,
		r.Sender, chainsend.SolanaConfirmed, chainsend.SolanaFailed, chainsend.RecoveryConfirmed, chainsend.RecoveryFailed)
	if err != nil {
		return err
	}
	if busy {
		return apperror.New(apperror.Conflict, errors.New("source has an outstanding payout"))
	}
	return nil
}

func (s *Service) estimateMove(ctx context.Context, r TreasuryMove, wallets []TreasuryAddress, node MoveEstimator) (int64, int64, error) {
	if err := s.store.checkMoveRoute(ctx, r, wallets); err != nil {
		return 0, 0, err
	}
	for _, network := range node.Catalog() {
		if network.ID != chainassets.SolanaDevnet || !network.Testnet || !network.Enabled {
			continue
		}
		for _, asset := range network.Assets {
			if asset.ID != r.AssetId {
				continue
			}
			fee, funding, err := node.TreasuryMoveFees(ctx, r.AssetId, r.Sender, r.Recipient, r.AmountAtoms)
			if err != nil {
				return 0, 0, err
			}
			if fee <= 0 || funding < 0 || (r.AssetId == chainassets.SolanaDevnetSOL && funding != 0) {
				return 0, 0, apperror.New(apperror.ServiceUnavailable, errors.New("invalid Devnet network costs"))
			}
			return fee, funding, nil
		}
		return 0, 0, apperror.New(apperror.InvalidArgument, errors.New("unsupported Devnet asset"))
	}
	return 0, 0, apperror.New(apperror.ServiceUnavailable, errors.New("Devnet disabled"))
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
	r.FeeLamports, r.FundingLamports, err = s.estimateMove(ctx, r, wallets, node)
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
		summary := fmt.Sprintf("%s %s %s -> %s %s atoms=%s gas=%d funding=%d", r.State, r.Purpose, r.Sender, r.Recipient, r.AssetId, r.AmountAtoms, r.FeeLamports, r.FundingLamports)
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

func (s *Service) AdminTreasuryMoves(ctx context.Context, a Actor, scope string, page int64) (items []TreasuryMove, more, enabled bool, err error) {
	if err = s.authorizeReconciliation(ctx, a, page); err != nil {
		return
	}
	query := "SELECT * FROM treasury_move"
	switch scope {
	case MoveActive:
		query += " WHERE active_sender IS NOT NULL"
	case ReconcileAll:
	default:
		err = apperror.New(apperror.InvalidArgument, nil)
		return
	}
	err = s.store.conn.QueryRowsCtx(ctx, &items, query+" ORDER BY id DESC LIMIT ? OFFSET ?", PageSize+1, (page-1)*PageSize)
	if len(items) > PageSize {
		items = items[:PageSize]
		more = true
	}
	return items, more, s.localPaymentsEnabled, err
}
