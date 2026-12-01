package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantPayableModel = (*customMerchantPayableModel)(nil)

type (
	// MerchantPayableModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantPayableModel.
	MerchantPayableModel interface {
		merchantPayableModel
		withSession(session sqlx.Session) MerchantPayableModel
	}

	customMerchantPayableModel struct {
		*defaultMerchantPayableModel
	}
)

// NewMerchantPayableModel returns a model for the database table.
func NewMerchantPayableModel(conn sqlx.SqlConn) MerchantPayableModel {
	return &customMerchantPayableModel{
		defaultMerchantPayableModel: newMerchantPayableModel(conn),
	}
}

func (m *customMerchantPayableModel) withSession(session sqlx.Session) MerchantPayableModel {
	return NewMerchantPayableModel(sqlx.NewSqlConnFromSession(session))
}
