package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantTonRefundFeeModel = (*customMerchantTonRefundFeeModel)(nil)

type (
	// MerchantTonRefundFeeModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantTonRefundFeeModel.
	MerchantTonRefundFeeModel interface {
		merchantTonRefundFeeModel
		withSession(session sqlx.Session) MerchantTonRefundFeeModel
	}

	customMerchantTonRefundFeeModel struct {
		*defaultMerchantTonRefundFeeModel
	}
)

// NewMerchantTonRefundFeeModel returns a model for the database table.
func NewMerchantTonRefundFeeModel(conn sqlx.SqlConn) MerchantTonRefundFeeModel {
	return &customMerchantTonRefundFeeModel{
		defaultMerchantTonRefundFeeModel: newMerchantTonRefundFeeModel(conn),
	}
}

func (m *customMerchantTonRefundFeeModel) withSession(session sqlx.Session) MerchantTonRefundFeeModel {
	return NewMerchantTonRefundFeeModel(sqlx.NewSqlConnFromSession(session))
}
