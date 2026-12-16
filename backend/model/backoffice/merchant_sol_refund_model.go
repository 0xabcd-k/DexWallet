package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantSolRefundModel = (*customMerchantSolRefundModel)(nil)

type (
	// MerchantSolRefundModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantSolRefundModel.
	MerchantSolRefundModel interface {
		merchantSolRefundModel
		withSession(session sqlx.Session) MerchantSolRefundModel
	}

	customMerchantSolRefundModel struct {
		*defaultMerchantSolRefundModel
	}
)

// NewMerchantSolRefundModel returns a model for the database table.
func NewMerchantSolRefundModel(conn sqlx.SqlConn) MerchantSolRefundModel {
	return &customMerchantSolRefundModel{
		defaultMerchantSolRefundModel: newMerchantSolRefundModel(conn),
	}
}

func (m *customMerchantSolRefundModel) withSession(session sqlx.Session) MerchantSolRefundModel {
	return NewMerchantSolRefundModel(sqlx.NewSqlConnFromSession(session))
}
