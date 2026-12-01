package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantProfileModel = (*customMerchantProfileModel)(nil)

type (
	// MerchantProfileModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantProfileModel.
	MerchantProfileModel interface {
		merchantProfileModel
		withSession(session sqlx.Session) MerchantProfileModel
	}

	customMerchantProfileModel struct {
		*defaultMerchantProfileModel
	}
)

// NewMerchantProfileModel returns a model for the database table.
func NewMerchantProfileModel(conn sqlx.SqlConn) MerchantProfileModel {
	return &customMerchantProfileModel{
		defaultMerchantProfileModel: newMerchantProfileModel(conn),
	}
}

func (m *customMerchantProfileModel) withSession(session sqlx.Session) MerchantProfileModel {
	return NewMerchantProfileModel(sqlx.NewSqlConnFromSession(session))
}
