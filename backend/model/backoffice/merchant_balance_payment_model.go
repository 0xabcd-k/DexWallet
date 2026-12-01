package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantBalancePaymentModel = (*customMerchantBalancePaymentModel)(nil)

type (
	// MerchantBalancePaymentModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantBalancePaymentModel.
	MerchantBalancePaymentModel interface {
		merchantBalancePaymentModel
		withSession(session sqlx.Session) MerchantBalancePaymentModel
	}

	customMerchantBalancePaymentModel struct {
		*defaultMerchantBalancePaymentModel
	}
)

// NewMerchantBalancePaymentModel returns a model for the database table.
func NewMerchantBalancePaymentModel(conn sqlx.SqlConn) MerchantBalancePaymentModel {
	return &customMerchantBalancePaymentModel{
		defaultMerchantBalancePaymentModel: newMerchantBalancePaymentModel(conn),
	}
}

func (m *customMerchantBalancePaymentModel) withSession(session sqlx.Session) MerchantBalancePaymentModel {
	return NewMerchantBalancePaymentModel(sqlx.NewSqlConnFromSession(session))
}
