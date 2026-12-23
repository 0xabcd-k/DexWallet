package user

import (
	"context"
	"slices"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	model "github.com/0xabcd-k/DexWallet/backend/model/user"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Values are persisted on the user row. Do not reuse a bit for another scope.
type TransactionScope int64

const (
	PersonalTransfer TransactionScope = 1 << 0
	MerchantPayment  TransactionScope = 1 << 1
	ChainDeposit     TransactionScope = 1 << 2
	USDWithdrawal    TransactionScope = 1 << 3
	RewardTransfer   TransactionScope = 1 << 4

	Restrict = "restrict"
	Restore  = "restore"
)

var transactionScopes = map[string]TransactionScope{
	"transfer":         PersonalTransfer,
	"merchant_payment": MerchantPayment,
	"deposit":          ChainDeposit,
	"withdrawal":       USDWithdrawal,
	"reward_transfer":  RewardTransfer,
}

func (scope TransactionScope) Blocked(mask int64) bool { return mask&int64(scope) != 0 }

func RestrictedScopes(mask int64) []string {
	active := make([]string, 0, len(transactionScopes))
	for name, scope := range transactionScopes {
		if scope.Blocked(mask) {
			active = append(active, name)
		}
	}
	slices.Sort(active)
	return active
}

// The same user lock serializes changes with admission of new transactions.
// Existing requests, identity restrictions and session versions remain intact.
func (s *Service) ChangeRestrictionInSession(ctx context.Context, tx sqlx.Session, id int64, name, operation string, revision int64) (*model.User, error) {
	scope, ok := transactionScopes[name]
	if !ok || revision < 0 || (operation != Restrict && operation != Restore) {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	m := s.users.WithSession(tx)
	u, err := m.FindForUpdate(ctx, id)
	if err != nil {
		return nil, err
	}
	if u.RestrictionRevision != revision || scope.Blocked(u.TransactionRestrictions) == (operation == Restrict) {
		return nil, apperror.New(apperror.Conflict, nil)
	}
	if operation == Restrict {
		u.TransactionRestrictions |= int64(scope)
	} else {
		u.TransactionRestrictions &^= int64(scope)
	}
	u.RestrictionRevision++
	return u, m.Update(ctx, u)
}
