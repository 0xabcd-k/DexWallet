package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantOrderModel = (*customMerchantOrderModel)(nil)

type (
	// MerchantOrderModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantOrderModel.
	MerchantOrderModel interface {
		merchantOrderModel
		withSession(session sqlx.Session) MerchantOrderModel
	}

	customMerchantOrderModel struct {
		*defaultMerchantOrderModel
	}
)

// NewMerchantOrderModel returns a model for the database table.
func NewMerchantOrderModel(conn sqlx.SqlConn) MerchantOrderModel {
	return &customMerchantOrderModel{
		defaultMerchantOrderModel: newMerchantOrderModel(conn),
	}
}

func (m *customMerchantOrderModel) withSession(session sqlx.Session) MerchantOrderModel {
	return NewMerchantOrderModel(sqlx.NewSqlConnFromSession(session))
}
