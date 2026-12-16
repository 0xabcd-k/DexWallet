package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantSolRefundFeeModel = (*customMerchantSolRefundFeeModel)(nil)

type (
	// MerchantSolRefundFeeModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantSolRefundFeeModel.
	MerchantSolRefundFeeModel interface {
		merchantSolRefundFeeModel
		withSession(session sqlx.Session) MerchantSolRefundFeeModel
	}

	customMerchantSolRefundFeeModel struct {
		*defaultMerchantSolRefundFeeModel
	}
)

// NewMerchantSolRefundFeeModel returns a model for the database table.
func NewMerchantSolRefundFeeModel(conn sqlx.SqlConn) MerchantSolRefundFeeModel {
	return &customMerchantSolRefundFeeModel{
		defaultMerchantSolRefundFeeModel: newMerchantSolRefundFeeModel(conn),
	}
}

func (m *customMerchantSolRefundFeeModel) withSession(session sqlx.Session) MerchantSolRefundFeeModel {
	return NewMerchantSolRefundFeeModel(sqlx.NewSqlConnFromSession(session))
}
