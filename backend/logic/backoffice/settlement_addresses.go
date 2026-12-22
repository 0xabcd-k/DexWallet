package backoffice

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	AddressApproved     = "approved"
	actionSubmitAddress = "submit_settlement_address"
	actionReviewAddress = "review_settlement_address"
)

type SettlementAddress = model.MerchantSettlementAddress

type SettlementAddresses struct {
	MerchantID, CurrentVersion, LatestVersion int64
	CanSubmit                                 bool
	Versions                                  []SettlementAddress
}

const addressSelect = "SELECT id,merchant_id,version,network,asset_id,address,state,decision_reason FROM merchant_settlement_address"

func acceptsAddresses(p Onboarding) bool { return p.State == Active || p.State == Paused }

func (s *Service) OwnSettlementAddresses(ctx context.Context, a Actor) (SettlementAddresses, error) {
	p, err := s.OwnOnboarding(ctx, a)
	if err != nil {
		return SettlementAddresses{}, err
	}
	return s.store.settlementAddresses(ctx, p)
}

func (m *store) settlementAddresses(ctx context.Context, p Onboarding) (SettlementAddresses, error) {
	result := SettlementAddresses{MerchantID: p.MerchantID, CanSubmit: acceptsAddresses(p)}
	if p.MerchantID == 0 {
		return result, nil
	}
	// Read both versions from one database snapshot even while another operator approves a change.
	err := m.conn.QueryRowsCtx(ctx, &result.Versions, addressSelect+` WHERE merchant_id=? AND
		(version=(SELECT MAX(version) FROM merchant_settlement_address WHERE merchant_id=?) OR
		 version=(SELECT MAX(version) FROM merchant_settlement_address WHERE merchant_id=? AND state=?))
		ORDER BY version DESC`, p.MerchantID, p.MerchantID, p.MerchantID, AddressApproved)
	if err != nil {
		return result, err
	}
	if len(result.Versions) > 0 {
		result.LatestVersion = result.Versions[0].Version
		result.CanSubmit = result.CanSubmit && result.Versions[0].State != Pending
	}
	for _, v := range result.Versions {
		if v.State == AddressApproved {
			result.CurrentVersion = v.Version
		}
	}
	return result, nil
}

func (m *store) addressVersion(ctx context.Context, merchant, version int64, lock bool) (SettlementAddress, error) {
	var row SettlementAddress
	q := addressSelect + " WHERE merchant_id=? AND version=?"
	if lock {
		q += " FOR UPDATE"
	}
	err := m.conn.QueryRowCtx(ctx, &row, q, merchant, version)
	if errors.Is(err, sqlx.ErrNotFound) {
		return row, apperror.New(apperror.NotFound, err)
	}
	return row, err
}

func (s *Service) OwnSettlementAddressVersion(ctx context.Context, a Actor, version int64) (SettlementAddress, error) {
	if version < 1 {
		return SettlementAddress{}, apperror.New(apperror.InvalidArgument, nil)
	}
	p, err := s.OwnOnboarding(ctx, a)
	if err != nil {
		return SettlementAddress{}, err
	}
	return s.store.addressVersion(ctx, p.MerchantID, version, false)
}

type SettlementAsset struct{ Network, AssetID, Symbol string }

func SettlementAssets(chains *chainassets.Service) []SettlementAsset {
	var options []SettlementAsset
	for _, n := range chains.Catalog() {
		if n.Testnet {
			for _, a := range n.Assets {
				options = append(options, SettlementAsset{n.ID, a.ID, a.Symbol})
			}
		}
	}
	return options
}

func settlementTarget(chains *chainassets.Service, input chainassets.TargetInput) (chainassets.Target, error) {
	for _, opt := range SettlementAssets(chains) {
		if opt.Network == input.Network && opt.AssetID == input.AssetID {
			return chains.ResolveTarget(input)
		}
	}
	return chainassets.Target{}, apperror.New(apperror.InvalidArgument, fmt.Errorf("unsupported settlement asset on %s", input.Network))
}

func (s *Service) SubmitSettlementAddress(ctx context.Context, a Actor, chains *chainassets.Service, idx string, expected int64, input chainassets.TargetInput) (row SettlementAddress, err error) {
	id, err := s.Decode(MerchantProfile, idx)
	if err != nil || expected < 0 {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	target, err := settlementTarget(chains, input)
	if err != nil {
		return row, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if err := s.merchantAccess(ctx, m, a, true); err != nil {
			return err
		}
		p, err := m.onboarding(ctx, a.ID, true)
		if err != nil {
			return err
		}
		if p.MerchantID != id {
			return apperror.New(apperror.NotFound, nil)
		}
		if !acceptsAddresses(p) {
			return apperror.New(apperror.Conflict, nil)
		}
		var last SettlementAddress
		err = m.conn.QueryRowCtx(ctx, &last, addressSelect+" WHERE merchant_id=? ORDER BY version DESC LIMIT 1", id)
		if err != nil && !errors.Is(err, sqlx.ErrNotFound) {
			return err
		}
		if last.Version != expected || last.State == Pending {
			return apperror.New(apperror.Conflict, nil)
		}
		row = SettlementAddress{
			MerchantId: id, Version: last.Version + 1, Network: target.Network,
			AssetId: target.AssetID, Address: target.Address, State: Pending,
		}
		_, err = model.NewMerchantSettlementAddressModel(m.conn).Insert(ctx, &row)
		if err != nil {
			return err
		}
		return s.audit(ctx, m, a, actionSubmitAddress, MerchantProfile, &Account{Id: id}, "", fmt.Sprintf("%s v%d", Pending, row.Version), "", ResultSuccess)
	})
	if err != nil {
		err = s.failure(ctx, a, actionSubmitAddress, MerchantProfile, &Account{Id: id}, "", err)
	}
	return row, err
}

func (s *Service) PendingSettlementAddresses(ctx context.Context, a Actor, page int64) ([]SettlementAddress, error) {
	if _, err := s.check(ctx, s.store, a, true, false); err != nil {
		return nil, err
	}
	if page < 1 || page > 1000000 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	var rows []SettlementAddress
	err := s.store.conn.QueryRowsCtx(ctx, &rows, addressSelect+" WHERE state=? ORDER BY id LIMIT ? OFFSET ?", Pending, PageSize, (page-1)*PageSize)
	return rows, err
}

func (s *Service) ReviewSettlementAddress(ctx context.Context, a Actor, chains *chainassets.Service, idx string, version int64, decision, reason string) (row SettlementAddress, err error) {
	id, err := s.Decode(MerchantProfile, idx)
	if err != nil || version < 1 || !reasonOK(reason) || (decision != Approve && decision != Return) {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	reason = strings.TrimSpace(reason)
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, err := s.check(ctx, m, a, true, true); err != nil {
			return err
		}
		row, err = m.addressVersion(ctx, id, version, true)
		if err != nil {
			return err
		}
		if row.State != Pending {
			return apperror.New(apperror.Conflict, nil)
		}
		row.State = Returned
		if decision == Approve {
			_, err := settlementTarget(chains, chainassets.TargetInput{Network: row.Network, AssetID: row.AssetId, Address: row.Address})
			if err != nil {
				return err
			}
			row.State = AddressApproved
		}
		row.DecisionReason = reason
		if _, err := m.conn.ExecCtx(ctx, "UPDATE merchant_settlement_address SET state=?,decision_reason=? WHERE merchant_id=? AND version=?", row.State, reason, id, version); err != nil {
			return err
		}
		return s.audit(ctx, m, a, actionReviewAddress, MerchantProfile, &Account{Id: id}, fmt.Sprintf("%s v%d", Pending, version), fmt.Sprintf("%s v%d", row.State, version), reason, ResultSuccess)
	})
	if err != nil {
		err = s.failure(ctx, a, actionReviewAddress, MerchantProfile, &Account{Id: id}, reason, err)
	}
	return row, err
}
