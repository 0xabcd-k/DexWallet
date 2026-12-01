package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantApplicationModel = (*customMerchantApplicationModel)(nil)

type (
	// MerchantApplicationModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantApplicationModel.
	MerchantApplicationModel interface {
		merchantApplicationModel
		withSession(session sqlx.Session) MerchantApplicationModel
	}

	customMerchantApplicationModel struct {
		*defaultMerchantApplicationModel
	}
)

// NewMerchantApplicationModel returns a model for the database table.
func NewMerchantApplicationModel(conn sqlx.SqlConn) MerchantApplicationModel {
	return &customMerchantApplicationModel{
		defaultMerchantApplicationModel: newMerchantApplicationModel(conn),
	}
}

func (m *customMerchantApplicationModel) withSession(session sqlx.Session) MerchantApplicationModel {
	return NewMerchantApplicationModel(sqlx.NewSqlConnFromSession(session))
}
