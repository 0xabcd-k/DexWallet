package backoffice

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	usermodel "github.com/0xabcd-k/DexWallet/backend/model/user"
	"github.com/0xabcd-k/DexWallet/backend/session"
	"github.com/golang-jwt/jwt/v4"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	requestLifetime  = 5 * time.Minute
	requestClockSkew = 30 * time.Second
	nonceKeyPrefix   = ":request_nonce:"
)

type MerchantRequestClaims struct {
	jwt.RegisteredClaims
	Version    int64  `json:"version"`
	Method     string `json:"method"`
	Target     string `json:"target"`
	BodySHA256 string `json:"body_sha256"`
}

type MerchantIdentity struct {
	MerchantID, OwnerID, Version int64
	MerchantIdx, State, TraceID  string
}
type merchantIdentityKey struct{}

func WithMerchantIdentity(ctx context.Context, id MerchantIdentity) context.Context {
	return context.WithValue(ctx, merchantIdentityKey{}, id)
}
func RequestMerchant(ctx context.Context) (MerchantIdentity, error) {
	id, ok := ctx.Value(merchantIdentityKey{}).(MerchantIdentity)
	if !ok {
		return id, session.ErrInvalid
	}
	return id, nil
}

func (c *MerchantRequestClaims) validRequest(aud, method, target string, body []byte, now time.Time) bool {
	if len(c.Audience) != 1 || c.Audience[0] != aud || c.Version < 1 || c.Method != method || c.Target != target ||
		c.IssuedAt == nil || c.ExpiresAt == nil || !c.ExpiresAt.After(c.IssuedAt.Time) ||
		c.ExpiresAt.Sub(c.IssuedAt.Time) > requestLifetime || c.IssuedAt.After(now.Add(requestClockSkew)) ||
		!now.Before(c.ExpiresAt.Time) || (c.NotBefore != nil && now.Before(c.NotBefore.Time)) {
		return false
	}
	if len(c.ID) != 32 || strings.ToLower(c.ID) != c.ID {
		return false
	}
	if _, err := hex.DecodeString(c.ID); err != nil {
		return false
	}
	sum := sha256.Sum256(body)
	return c.BodySHA256 == hex.EncodeToString(sum[:])
}

func (s *Service) VerifyMerchantRequest(ctx context.Context, raw, method, target string, body []byte) (MerchantIdentity, error) {
	var identity MerchantIdentity
	if len(raw) == 0 || len(raw) > session.MaxTokenBytes {
		return identity, session.ErrInvalid
	}
	claims := new(MerchantRequestClaims)
	parser := jwt.NewParser(jwt.WithValidMethods([]string{jwt.SigningMethodES256.Alg()}), jwt.WithoutClaimsValidation())
	var sourceErr error
	token, err := parser.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodES256 || !claims.validRequest(s.merchantAudience, method, target, body, time.Now()) {
			return nil, session.ErrInvalid
		}
		id, err := s.Decode(MerchantProfile, claims.Issuer)
		if err != nil {
			return nil, session.ErrInvalid
		}
		var row struct {
			OwnerID   int64          `db:"owner_id"`
			PublicKey sql.NullString `db:"public_key"`
			Version   int64          `db:"version"`
			State     string         `db:"state"`
		}
		// Check the latest revision, including revocations. Filtering by the claimed
		// revision or dropping rows with a NULL key here would enable retired keys.
		err = s.store.conn.QueryRowCtx(ctx, &row, `SELECT u.id AS owner_id,k.public_key,k.version,p.state
			FROM merchant_api_credential k JOIN merchant_profile p ON p.id=k.merchant_id
			JOIN merchant_enterprise e ON e.id=p.enterprise_id JOIN merchant_user u ON u.id=e.main_account_id
			WHERE p.id=? AND p.state IN (?,?) AND u.status=? AND u.must_change_password=0
			ORDER BY k.version DESC LIMIT 1`, id, Active, Paused, usermodel.StatusActive)
		if errors.Is(err, sqlx.ErrNotFound) {
			return nil, session.ErrInvalid
		}
		if err != nil {
			sourceErr = apperror.New(apperror.ServiceUnavailable, err)
			return nil, sourceErr
		}
		if !row.PublicKey.Valid || claims.Version != row.Version {
			return nil, session.ErrInvalid
		}
		der, err := base64.StdEncoding.DecodeString(row.PublicKey.String)
		if err != nil {
			sourceErr = err
			return nil, err
		}
		pub, err := parseMerchantPublicKey(der)
		if err != nil {
			sourceErr = err
			return nil, err
		}
		identity = MerchantIdentity{OwnerID: row.OwnerID, MerchantID: id, MerchantIdx: claims.Issuer, Version: row.Version, State: row.State}
		return pub, nil
	})
	if sourceErr != nil {
		return MerchantIdentity{}, sourceErr
	}
	if err != nil || !token.Valid || !time.Now().Before(claims.ExpiresAt.Time) {
		return MerchantIdentity{}, session.ErrInvalid
	}
	key := s.merchantAudience + nonceKeyPrefix + strconv.FormatInt(identity.MerchantID, 10) + ":" + claims.ID
	accepted, err := s.requestNonces.SetNX(ctx, key, "1", requestLifetime+requestClockSkew).Result()
	if err != nil {
		return MerchantIdentity{}, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("consume merchant request nonce: %w", err))
	}
	if !accepted {
		return MerchantIdentity{}, apperror.New(apperror.Conflict, nil)
	}
	return identity, nil
}
