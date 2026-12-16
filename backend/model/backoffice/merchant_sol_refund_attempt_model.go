package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantSolRefundAttemptModel = (*customMerchantSolRefundAttemptModel)(nil)

type (
	// MerchantSolRefundAttemptModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantSolRefundAttemptModel.
	MerchantSolRefundAttemptModel interface {
		merchantSolRefundAttemptModel
		withSession(session sqlx.Session) MerchantSolRefundAttemptModel
	}

	customMerchantSolRefundAttemptModel struct {
		*defaultMerchantSolRefundAttemptModel
	}
)

// NewMerchantSolRefundAttemptModel returns a model for the database table.
func NewMerchantSolRefundAttemptModel(conn sqlx.SqlConn) MerchantSolRefundAttemptModel {
	return &customMerchantSolRefundAttemptModel{
		defaultMerchantSolRefundAttemptModel: newMerchantSolRefundAttemptModel(conn),
	}
}

func (m *customMerchantSolRefundAttemptModel) withSession(session sqlx.Session) MerchantSolRefundAttemptModel {
	return NewMerchantSolRefundAttemptModel(sqlx.NewSqlConnFromSession(session))
}
