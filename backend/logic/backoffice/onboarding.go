package backoffice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/go-sql-driver/mysql"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	Enterprise      Realm = "enterprise"
	MerchantProfile Realm = "merchant_profile"

	Unbound  = "unbound"
	Ready    = "ready"
	Draft    = "draft"
	Pending  = "pending"
	Returned = "returned"
	Active   = "active"
	Paused   = "paused"

	SaveDraft         = "save"
	SubmitApplication = "submit"
	Approve           = "approve"
	Return            = "return"
	Pause             = "pause"
	Resume            = "resume"

	actionBind   = "bind_enterprise"
	actionSave   = "save_merchant"
	actionReview = "review_merchant"
)

type MerchantDetails struct {
	LegalName, Region, RegistrationNumber, ContactName, ContactEmail, DisplayName, Purpose string
}

func (d *MerchantDetails) normalize(submit bool) error {
	for _, f := range []struct {
		text  *string
		limit int
	}{
		{&d.LegalName, 160}, {&d.Region, 64}, {&d.RegistrationNumber, 96}, {&d.ContactName, 96},
		{&d.ContactEmail, 254}, {&d.DisplayName, 120}, {&d.Purpose, 512},
	} {
		*f.text = strings.TrimSpace(*f.text)
		if utf8.RuneCountInString(*f.text) > f.limit || (submit && *f.text == "") {
			return apperror.New(apperror.InvalidArgument, nil)
		}
	}
	if d.ContactEmail != "" {
		email, err := emailAddress(d.ContactEmail)
		if err != nil {
			return err
		}
		d.ContactEmail = email
	}
	return nil
}

type Onboarding struct {
	AccountID     int64  `db:"account_id"`
	AccountStatus string `db:"account_status"`
	EnterpriseID  int64  `db:"enterprise_id"`
	MerchantID    int64  `db:"merchant_id"`
	AccountEmail  string `db:"email"`
	State         string `db:"state"`
	Revision      int64  `db:"revision"`
	Reason        string `db:"reason"`
	DetailsJSON   string `db:"details_json"`
}

const onboardingSelect = `SELECT u.id AS account_id, u.status AS account_status, u.email, COALESCE(e.id,0) AS enterprise_id, COALESCE(p.id,0) AS merchant_id,
	COALESCE(p.state, IF(e.id IS NULL,'unbound','ready')) AS state, COALESCE(p.revision,0) AS revision,
	COALESCE(p.decision_reason,'') AS reason, COALESCE(p.details_json,'{}') AS details_json
	FROM merchant_user u LEFT JOIN merchant_enterprise e ON e.main_account_id=u.id
	LEFT JOIN merchant_profile p ON p.enterprise_id=e.id`

func (m *store) onboarding(ctx context.Context, owner int64, lock bool) (Onboarding, error) {
	query := onboardingSelect + " WHERE u.id=?"
	if lock {
		query += " FOR UPDATE"
	}
	var row Onboarding
	err := m.conn.QueryRowCtx(ctx, &row, query, owner)
	if errors.Is(err, sqlx.ErrNotFound) {
		return row, apperror.New(apperror.NotFound, err)
	}
	return row, err
}

func (s *Service) merchantAccess(ctx context.Context, m *store, a Actor, lock bool) error {
	if a.Realm != Merchant {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	u, err := s.check(ctx, m, a, false, lock)
	if err != nil {
		return err
	}
	if u.MustChangePassword != 0 {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	return nil
}

func (s *Service) OwnOnboarding(ctx context.Context, a Actor) (Onboarding, error) {
	if err := s.merchantAccess(ctx, s.store, a, false); err != nil {
		return Onboarding{}, err
	}
	return s.store.onboarding(ctx, a.ID, false)
}

func (s *Service) BindEnterprise(ctx context.Context, a Actor, accountIdx, reason string) (row Onboarding, err error) {
	id, err := s.target(Merchant, accountIdx, reason)
	if err != nil {
		return row, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, err := s.check(ctx, m, a, true, true); err != nil {
			return err
		}
		row, err = m.onboarding(ctx, id, true)
		if err != nil || row.EnterpriseID != 0 {
			return err
		}
		res, err := model.NewMerchantEnterpriseModel(m.conn).Insert(ctx, &model.MerchantEnterprise{MainAccountId: id})
		if err != nil {
			return err
		}
		row.EnterpriseID, err = res.LastInsertId()
		if err != nil {
			return err
		}
		row.State = Ready
		return s.audit(ctx, m, a, actionBind, Enterprise, &Account{Id: row.EnterpriseID, Email: row.AccountEmail}, Unbound, Ready, reason, ResultSuccess)
	})
	if err != nil {
		err = s.failure(ctx, a, actionBind, Merchant, &Account{Id: id}, reason, err)
	}
	return row, err
}

func (s *Service) SaveApplication(ctx context.Context, a Actor, entity string, rev int64, op string, details MerchantDetails) (row Onboarding, err error) {
	if op != SaveDraft && op != SubmitApplication || rev < 0 {
		return row, apperror.New(apperror.InvalidArgument, nil)
	}
	eid, err := s.Decode(Enterprise, entity)
	if err != nil {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	if err = details.normalize(op == SubmitApplication); err != nil {
		return row, err
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return row, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if err := s.merchantAccess(ctx, m, a, true); err != nil {
			return err
		}
		row, err = m.onboarding(ctx, a.ID, true)
		if err != nil {
			return err
		}
		if row.EnterpriseID != eid {
			return apperror.New(apperror.NotFound, nil)
		}
		if row.Revision != rev || (row.State != Ready && row.State != Draft && row.State != Returned) {
			return apperror.New(apperror.Conflict, nil)
		}
		before := row.State
		row.State = Draft
		if op == SubmitApplication {
			row.State = Pending
			row.Reason = ""
		}
		row.Revision++
		row.DetailsJSON = string(raw)
		profiles := model.NewMerchantProfileModel(m.conn)
		p := &model.MerchantProfile{Id: row.MerchantID, EnterpriseId: eid, Revision: row.Revision, State: row.State, DetailsJson: row.DetailsJSON, DecisionReason: row.Reason}
		if row.MerchantID == 0 {
			res, err := profiles.Insert(ctx, p)
			if err != nil {
				return err
			}
			row.MerchantID, err = res.LastInsertId()
			if err != nil {
				return err
			}
		} else if err := profiles.Update(ctx, p); err != nil {
			return err
		}
		if op == SubmitApplication {
			_, err := m.conn.ExecCtx(ctx, "INSERT INTO merchant_application(merchant_id, revision, details_json) VALUES(?,?,?)", row.MerchantID, row.Revision, row.DetailsJSON)
			if err != nil {
				return err
			}
		}
		return s.audit(ctx, m, a, actionSave, MerchantProfile, &Account{Id: row.MerchantID}, before, fmt.Sprintf("%s v%d", row.State, row.Revision), op, ResultSuccess)
	})
	if err != nil {
		err = s.failure(ctx, a, actionSave, Enterprise, &Account{Id: eid}, op, err)
	}
	return row, err
}

func (s *Service) Applications(ctx context.Context, a Actor, q QueuePage) ([]Onboarding, error) {
	focus, err := s.adminFocus(ctx, a, q, MerchantProfile)
	if err != nil {
		return nil, err
	}
	var rows []Onboarding
	err = s.store.conn.QueryRowsCtx(ctx, &rows, onboardingSelect+" WHERE p.state<>? AND (?=0 OR (p.id=? AND p.revision=? AND p.state=?)) ORDER BY p.id DESC LIMIT ? OFFSET ?", Draft, focus, focus, q.Version, Pending, PageSize, (q.Page-1)*PageSize)
	return rows, err
}

func (s *Service) ReviewApplication(ctx context.Context, a Actor, idx string, rev int64, decision, reason string) (row Onboarding, err error) {
	id, err := s.Decode(MerchantProfile, idx)
	if err != nil || !reasonOK(reason) || rev <= 0 {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	var from, to string
	switch decision {
	case Approve:
		from, to = Pending, Active
	case Return:
		from, to = Pending, Returned
	case Pause:
		from, to = Active, Paused
	case Resume:
		from, to = Paused, Active
	default:
		return row, apperror.New(apperror.InvalidArgument, nil)
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, err := s.check(ctx, m, a, true, true); err != nil {
			return err
		}
		// Ownership is immutable. All writers then lock the same main account before editing its profile.
		var owner int64
		err := m.conn.QueryRowCtx(ctx, &owner, `SELECT e.main_account_id FROM merchant_profile p
			JOIN merchant_enterprise e ON e.id=p.enterprise_id WHERE p.id=?`, id)
		if errors.Is(err, sqlx.ErrNotFound) {
			return apperror.New(apperror.NotFound, err)
		}
		if err != nil {
			return err
		}
		row, err = m.onboarding(ctx, owner, true)
		if err != nil {
			return err
		}
		if row.State != from || row.Revision != rev {
			return apperror.New(apperror.Conflict, nil)
		}
		if decision == Approve {
			// Only an approved application may reserve a registered enterprise identity.
			var details MerchantDetails
			if err := json.Unmarshal([]byte(row.DetailsJSON), &details); err != nil {
				return err
			}
			_, err := m.conn.ExecCtx(ctx, "UPDATE merchant_enterprise SET registration_region=?, registration_number=? WHERE id=?", strings.ToUpper(details.Region), strings.ToUpper(details.RegistrationNumber), row.EnterpriseID)
			var duplicate *mysql.MySQLError
			if errors.As(err, &duplicate) && duplicate.Number == 1062 {
				return apperror.New(apperror.MerchantRegistrationInUse, err)
			}
			if err != nil {
				return err
			}
		}
		row.Revision++
		row.State = to
		row.Reason = strings.TrimSpace(reason)
		if _, err = m.conn.ExecCtx(ctx, "UPDATE merchant_profile SET state=?,revision=?,decision_reason=? WHERE id=?", to, row.Revision, row.Reason, id); err != nil {
			return err
		}
		return s.audit(ctx, m, a, actionReview, MerchantProfile, &Account{Id: id}, fmt.Sprintf("%s v%d", from, rev), fmt.Sprintf("%s v%d", to, row.Revision), row.Reason, ResultSuccess)
	})
	if err != nil {
		err = s.failure(ctx, a, actionReview, MerchantProfile, &Account{Id: id}, reason, err)
	}
	return row, err
}
