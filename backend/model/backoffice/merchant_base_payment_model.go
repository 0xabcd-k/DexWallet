package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantBasePaymentModel = (*customMerchantBasePaymentModel)(nil)

type (
	// MerchantBasePaymentModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantBasePaymentModel.
	MerchantBasePaymentModel interface {
		merchantBasePaymentModel
		withSession(session sqlx.Session) MerchantBasePaymentModel
	}

	customMerchantBasePaymentModel struct {
		*defaultMerchantBasePaymentModel
	}
)

// NewMerchantBasePaymentModel returns a model for the database table.
func NewMerchantBasePaymentModel(conn sqlx.SqlConn) MerchantBasePaymentModel {
	return &customMerchantBasePaymentModel{
		defaultMerchantBasePaymentModel: newMerchantBasePaymentModel(conn),
	}
}

func (m *customMerchantBasePaymentModel) withSession(session sqlx.Session) MerchantBasePaymentModel {
	return NewMerchantBasePaymentModel(sqlx.NewSqlConnFromSession(session))
}
