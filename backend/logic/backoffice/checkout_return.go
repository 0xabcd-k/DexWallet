package backoffice

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	ReturnSave           = "save"
	ReturnDisable        = "disable"
	actionCheckoutReturn = "merchant_checkout_return"
)

type CheckoutReturnTarget struct {
	MerchantIdx string
	URL         string
}

type CheckoutReturnCommand struct {
	MerchantIdx, Operation, TargetURL, Reason string
	ExpectedVersion                           int64
}

// Only exact, operator-approved landing pages. No URL templates, encoded
// separators, dot segments, query strings, credentials or callback tokens.
var checkoutPath = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)*/?$`)

func validCheckoutTarget(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 512 || u.Scheme != "https" || len(u.Host) > 253 ||
		!webhookHost.MatchString(u.Host) || strings.HasSuffix(u.Host, ".localhost") || strings.HasSuffix(u.Host, ".local") ||
		u.Host != strings.ToLower(u.Host) || !checkoutPath.MatchString(u.Path) || raw != "https://"+u.Host+u.Path {
		return false
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func (s *Service) configureCheckoutTargets(targets []CheckoutReturnTarget) error {
	s.checkoutTargets = make(map[int64][]string)
	for i, target := range targets {
		id, err := s.Decode(MerchantProfile, target.MerchantIdx)
		if err != nil || id <= 0 || !validCheckoutTarget(target.URL) {
			return fmt.Errorf("invalid Backoffice.CheckoutReturnTargets[%d] merchant idx or HTTPS landing page", i)
		}
		if !slices.Contains(s.checkoutTargets[id], target.URL) {
			s.checkoutTargets[id] = append(s.checkoutTargets[id], target.URL)
		}
	}
	return nil
}

func (m *store) checkoutReturn(ctx context.Context, merchant int64) (model.MerchantCheckoutReturn, error) {
	row, err := model.NewMerchantCheckoutReturnModel(m.conn).FindOne(ctx, merchant)
	if errors.Is(err, sqlx.ErrNotFound) {
		return model.MerchantCheckoutReturn{MerchantId: merchant}, nil
	}
	if err != nil {
		return model.MerchantCheckoutReturn{}, err
	}
	return *row, nil
}

func (s *Service) ChangeCheckoutReturn(ctx context.Context, a Actor, in CheckoutReturnCommand) error {
	id, err := s.Decode(MerchantProfile, in.MerchantIdx)
	if err != nil || id <= 0 || in.ExpectedVersion < 0 || !reasonOK(in.Reason) {
		return apperror.New(apperror.InvalidArgument, err)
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
		if p.State != Active && p.State != Paused {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		if !(in.Operation == ReturnDisable && in.TargetURL == "" || in.Operation == ReturnSave && slices.Contains(s.checkoutTargets[id], in.TargetURL)) {
			return apperror.New(apperror.InvalidArgument, nil)
		}
		current, err := m.checkoutReturn(ctx, id)
		if err != nil {
			return err
		}
		if current.Version != in.ExpectedVersion || current.TargetUrl == in.TargetURL {
			return apperror.New(apperror.Conflict, nil)
		}
		_, err = tx.ExecCtx(ctx, `INSERT INTO merchant_checkout_return(merchant_id,version,target_url) VALUES(?,1,?)
            ON DUPLICATE KEY UPDATE version=version+1,target_url=?`, id, in.TargetURL, in.TargetURL)
		if err != nil {
			return err
		}
		return s.audit(ctx, m, a, actionCheckoutReturn, MerchantProfile, &Account{Id: id}, current.TargetUrl, in.TargetURL, in.Reason, ResultSuccess)
	})
	if err != nil {
		return s.failure(ctx, a, actionCheckoutReturn, MerchantProfile, &Account{Id: id}, in.Reason, err)
	}
	return nil
}

// Order creation holds the merchant lock, shared with changes to the target.
// Revocation and replacement never repoint an existing order.
func (s *Service) activeCheckoutReturn(ctx context.Context, m *store, id int64) (model.MerchantCheckoutReturn, error) {
	if len(s.checkoutTargets[id]) == 0 {
		return model.MerchantCheckoutReturn{}, nil
	}
	current, err := m.checkoutReturn(ctx, id)
	if err != nil || !slices.Contains(s.checkoutTargets[id], current.TargetUrl) {
		return model.MerchantCheckoutReturn{}, err
	}
	return current, nil
}

func (s *Service) checkoutReturnURL(ctx context.Context, order model.MerchantOrder) (string, error) {
	if order.ReturnVersion == 0 {
		return "", nil
	}
	current, err := s.activeCheckoutReturn(ctx, s.store, order.MerchantId)
	if err != nil || current.Version != order.ReturnVersion {
		return "", err
	}
	return current.TargetUrl, nil
}
