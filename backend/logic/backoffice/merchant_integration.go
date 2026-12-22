package backoffice

import (
	"context"
	"errors"
	"time"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const WebhookTestNone = "none"

type MerchantIntegration struct {
	ReturnVersion          int64
	ReturnURL              string
	AllowedReturns         []string
	Profile                Onboarding
	Credential             CredentialSummary
	Addresses              SettlementAddresses
	Webhook                IntegrationWebhook
	BalancePaymentsEnabled bool
}

type IntegrationWebhook struct {
	Version                       int64
	Endpoint, PublicKey, Audience string
	TestState                     string
	TestCreatedAt                 time.Time
	Available                     bool
}

// Read the profile, credential and destination versions together. This page
// never queues a delivery or returns the merchant's order history.
func (s *Service) OwnMerchantIntegration(ctx context.Context, a Actor) (v MerchantIntegration, err error) {
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if e := s.merchantAccess(ctx, m, a, false); e != nil {
			return e
		}
		p, e := m.onboarding(ctx, a.ID, false)
		if e != nil {
			return e
		}
		v.Profile = p
		v.Credential.State = CredentialNone
		v.Webhook.TestState = WebhookTestNone
		if p.State != Active && p.State != Paused {
			return nil
		}
		v.BalancePaymentsEnabled = p.State == Active && s.localPaymentsEnabled
		key, e := m.latestCredential(ctx, p.MerchantID)
		if e != nil {
			return e
		}
		if v.Credential, e = s.credentialSummary(p, key); e != nil {
			return e
		}
		if v.Addresses, e = m.settlementAddresses(ctx, p); e != nil {
			return e
		}
		target, e := m.checkoutReturn(ctx, p.MerchantID)
		if e != nil {
			return e
		}
		v.ReturnVersion, v.ReturnURL = target.Version, target.TargetUrl
		v.AllowedReturns = s.checkoutTargets[p.MerchantID]
		hook, e := m.webhookSettings(ctx, p.MerchantID)
		if e != nil {
			return e
		}
		w := &v.Webhook
		w.Endpoint, w.Version = hook.Endpoint, hook.Version
		if s.WebhooksEnabled() {
			w.Available = true
			w.PublicKey, w.Audience = s.webhook.publicKey, s.webhook.audience
		}
		if hook.Endpoint == "" {
			return nil
		}
		// Tests have no order. A successful payment event or a test for a
		// previous address must never mark the current version as tested.
		var test struct {
			State     string    `db:"state"`
			CreatedAt time.Time `db:"created_at"`
		}
		e = tx.QueryRowCtx(ctx, &test, `SELECT state,created_at FROM merchant_delivery
            WHERE merchant_id=? AND endpoint_version=? AND order_id IS NULL
            ORDER BY id DESC LIMIT 1`, p.MerchantID, hook.Version)
		if errors.Is(e, sqlx.ErrNotFound) {
			return nil
		}
		if e != nil {
			return e
		}
		w.TestState, w.TestCreatedAt = test.State, test.CreatedAt
		return nil
	})
	return v, err
}
