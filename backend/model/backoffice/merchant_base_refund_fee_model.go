package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantBaseRefundFeeModel = (*customMerchantBaseRefundFeeModel)(nil)

type (
	// MerchantBaseRefundFeeModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantBaseRefundFeeModel.
	MerchantBaseRefundFeeModel interface {
		merchantBaseRefundFeeModel
		withSession(session sqlx.Session) MerchantBaseRefundFeeModel
	}

	customMerchantBaseRefundFeeModel struct {
		*defaultMerchantBaseRefundFeeModel
	}
)

// NewMerchantBaseRefundFeeModel returns a model for the database table.
func NewMerchantBaseRefundFeeModel(conn sqlx.SqlConn) MerchantBaseRefundFeeModel {
	return &customMerchantBaseRefundFeeModel{
		defaultMerchantBaseRefundFeeModel: newMerchantBaseRefundFeeModel(conn),
	}
}

func (m *customMerchantBaseRefundFeeModel) withSession(session sqlx.Session) MerchantBaseRefundFeeModel {
	return NewMerchantBaseRefundFeeModel(sqlx.NewSqlConnFromSession(session))
}
