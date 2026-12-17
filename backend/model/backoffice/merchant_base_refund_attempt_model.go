package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantBaseRefundAttemptModel = (*customMerchantBaseRefundAttemptModel)(nil)

type (
	// MerchantBaseRefundAttemptModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantBaseRefundAttemptModel.
	MerchantBaseRefundAttemptModel interface {
		merchantBaseRefundAttemptModel
		withSession(session sqlx.Session) MerchantBaseRefundAttemptModel
	}

	customMerchantBaseRefundAttemptModel struct {
		*defaultMerchantBaseRefundAttemptModel
	}
)

// NewMerchantBaseRefundAttemptModel returns a model for the database table.
func NewMerchantBaseRefundAttemptModel(conn sqlx.SqlConn) MerchantBaseRefundAttemptModel {
	return &customMerchantBaseRefundAttemptModel{
		defaultMerchantBaseRefundAttemptModel: newMerchantBaseRefundAttemptModel(conn),
	}
}

func (m *customMerchantBaseRefundAttemptModel) withSession(session sqlx.Session) MerchantBaseRefundAttemptModel {
	return NewMerchantBaseRefundAttemptModel(sqlx.NewSqlConnFromSession(session))
}
