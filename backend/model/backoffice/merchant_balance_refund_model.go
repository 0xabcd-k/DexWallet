package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantBalanceRefundModel = (*customMerchantBalanceRefundModel)(nil)

type (
	// MerchantBalanceRefundModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantBalanceRefundModel.
	MerchantBalanceRefundModel interface {
		merchantBalanceRefundModel
		withSession(session sqlx.Session) MerchantBalanceRefundModel
	}

	customMerchantBalanceRefundModel struct {
		*defaultMerchantBalanceRefundModel
	}
)

// NewMerchantBalanceRefundModel returns a model for the database table.
func NewMerchantBalanceRefundModel(conn sqlx.SqlConn) MerchantBalanceRefundModel {
	return &customMerchantBalanceRefundModel{
		defaultMerchantBalanceRefundModel: newMerchantBalanceRefundModel(conn),
	}
}

func (m *customMerchantBalanceRefundModel) withSession(session sqlx.Session) MerchantBalanceRefundModel {
	return NewMerchantBalanceRefundModel(sqlx.NewSqlConnFromSession(session))
}
