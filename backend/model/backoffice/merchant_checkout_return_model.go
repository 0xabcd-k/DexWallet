package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantCheckoutReturnModel = (*customMerchantCheckoutReturnModel)(nil)

type (
	// MerchantCheckoutReturnModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantCheckoutReturnModel.
	MerchantCheckoutReturnModel interface {
		merchantCheckoutReturnModel
		withSession(session sqlx.Session) MerchantCheckoutReturnModel
	}

	customMerchantCheckoutReturnModel struct {
		*defaultMerchantCheckoutReturnModel
	}
)

// NewMerchantCheckoutReturnModel returns a model for the database table.
func NewMerchantCheckoutReturnModel(conn sqlx.SqlConn) MerchantCheckoutReturnModel {
	return &customMerchantCheckoutReturnModel{
		defaultMerchantCheckoutReturnModel: newMerchantCheckoutReturnModel(conn),
	}
}

func (m *customMerchantCheckoutReturnModel) withSession(session sqlx.Session) MerchantCheckoutReturnModel {
	return NewMerchantCheckoutReturnModel(sqlx.NewSqlConnFromSession(session))
}
