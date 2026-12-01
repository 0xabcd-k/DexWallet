package backoffice

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/go-sql-driver/mysql"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	CredentialNone    = "none"
	CredentialRevoked = "revoked"
	RegisterKey       = "register"
	RevokeKey         = "revoke"
	actionCredential  = "change_merchant_api_key"
)

type CredentialSummary struct {
	MerchantID, Version          int64
	CanManage                    bool
	State, Fingerprint, Audience string
}

func parseMerchantPublicKey(der []byte) (*ecdsa.PublicKey, error) {
	pub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, err
	}
	key, ok := pub.(*ecdsa.PublicKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("expected P-256 public key")
	}
	return key, nil
}

func credentialKey(op, publicPEM string) (sql.NullString, error) {
	if op == RevokeKey && publicPEM == "" {
		return sql.NullString{}, nil
	}
	if op != RegisterKey || len(publicPEM) > 1024 {
		return sql.NullString{}, apperror.New(apperror.InvalidArgument, nil)
	}
	publicPEM = strings.TrimSpace(publicPEM)
	block, rest := pem.Decode([]byte(publicPEM))
	if !strings.HasPrefix(publicPEM, "-----BEGIN PUBLIC KEY-----") || block == nil || block.Type != "PUBLIC KEY" || len(rest) != 0 || len(block.Headers) != 0 {
		return sql.NullString{}, apperror.New(apperror.InvalidArgument, nil)
	}
	key, err := parseMerchantPublicKey(block.Bytes)
	if err != nil {
		return sql.NullString{}, apperror.New(apperror.InvalidArgument, err)
	}
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return sql.NullString{}, err
	}
	return sql.NullString{String: base64.StdEncoding.EncodeToString(der), Valid: true}, nil
}

func (m *store) latestCredential(ctx context.Context, id int64) (row model.MerchantApiCredential, err error) {
	err = m.conn.QueryRowCtx(ctx, &row, "SELECT id,merchant_id,version,public_key FROM merchant_api_credential WHERE merchant_id=? ORDER BY version DESC LIMIT 1", id)
	if errors.Is(err, sqlx.ErrNotFound) {
		return row, nil
	}
	return row, err
}

func (s *Service) credentialSummary(p Onboarding, row model.MerchantApiCredential) (CredentialSummary, error) {
	v := CredentialSummary{MerchantID: p.MerchantID, Version: row.Version, CanManage: p.State == Active || p.State == Paused, State: CredentialNone, Audience: s.merchantAudience}
	if row.Version == 0 {
		return v, nil
	}
	v.State = CredentialRevoked
	if row.PublicKey.Valid {
		der, err := base64.StdEncoding.DecodeString(row.PublicKey.String)
		if err != nil {
			return v, err
		}
		hash := sha256.Sum256(der)
		v.State = Active
		v.Fingerprint = hex.EncodeToString(hash[:])
	}
	return v, nil
}

func (s *Service) OwnCredential(ctx context.Context, a Actor) (CredentialSummary, error) {
	p, err := s.OwnOnboarding(ctx, a)
	if err != nil {
		return CredentialSummary{}, err
	}
	row, err := s.store.latestCredential(ctx, p.MerchantID)
	if err != nil {
		return CredentialSummary{}, err
	}
	return s.credentialSummary(p, row)
}

func (s *Service) ChangeCredential(ctx context.Context, a Actor, idx string, expected int64, op, publicPEM, reason string) (result CredentialSummary, err error) {
	id, err := s.Decode(MerchantProfile, idx)
	if err != nil || expected < 0 || !reasonOK(reason) {
		return result, apperror.New(apperror.InvalidArgument, err)
	}
	key, err := credentialKey(op, publicPEM)
	if err != nil {
		return result, err
	}
	reason = strings.TrimSpace(reason)
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if err := s.merchantAccess(ctx, m, a, true); err != nil {
			return err
		}
		p, err := m.onboarding(ctx, a.ID, true)
		if err != nil {
			return err
		}
		if id != p.MerchantID {
			return apperror.New(apperror.NotFound, nil)
		}
		if p.State != Active && p.State != Paused {
			return apperror.New(apperror.Conflict, nil)
		}
		last, err := m.latestCredential(ctx, id)
		if err != nil {
			return err
		}
		if last.Version != expected || (op == RevokeKey && !last.PublicKey.Valid) {
			return apperror.New(apperror.Conflict, nil)
		}
		row := model.MerchantApiCredential{MerchantId: id, Version: last.Version + 1, PublicKey: key}
		_, err = model.NewMerchantApiCredentialModel(m.conn).Insert(ctx, &row)
		var duplicate *mysql.MySQLError
		if errors.As(err, &duplicate) && duplicate.Number == 1062 {
			return apperror.New(apperror.Conflict, err)
		}
		if err != nil {
			return err
		}
		result, err = s.credentialSummary(p, row)
		if err != nil {
			return err
		}
		return s.audit(ctx, m, a, actionCredential, MerchantProfile, &Account{Id: id}, fmt.Sprintf("v%d", last.Version), fmt.Sprintf("%s v%d %s", result.State, result.Version, result.Fingerprint), reason, ResultSuccess)
	})
	if err != nil {
		err = s.failure(ctx, a, actionCredential, MerchantProfile, &Account{Id: id}, reason, err)
	}
	return result, err
}
