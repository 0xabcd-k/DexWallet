package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantTonChangeModel = (*customMerchantTonChangeModel)(nil)

type (
	// MerchantTonChangeModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantTonChangeModel.
	MerchantTonChangeModel interface {
		merchantTonChangeModel
		withSession(session sqlx.Session) MerchantTonChangeModel
	}

	customMerchantTonChangeModel struct {
		*defaultMerchantTonChangeModel
	}
)

// NewMerchantTonChangeModel returns a model for the database table.
func NewMerchantTonChangeModel(conn sqlx.SqlConn) MerchantTonChangeModel {
	return &customMerchantTonChangeModel{
		defaultMerchantTonChangeModel: newMerchantTonChangeModel(conn),
	}
}

func (m *customMerchantTonChangeModel) withSession(session sqlx.Session) MerchantTonChangeModel {
	return NewMerchantTonChangeModel(sqlx.NewSqlConnFromSession(session))
}
