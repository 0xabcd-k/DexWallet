package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantTonRefundAttemptModel = (*customMerchantTonRefundAttemptModel)(nil)

type (
	// MerchantTonRefundAttemptModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantTonRefundAttemptModel.
	MerchantTonRefundAttemptModel interface {
		merchantTonRefundAttemptModel
		withSession(session sqlx.Session) MerchantTonRefundAttemptModel
	}

	customMerchantTonRefundAttemptModel struct {
		*defaultMerchantTonRefundAttemptModel
	}
)

// NewMerchantTonRefundAttemptModel returns a model for the database table.
func NewMerchantTonRefundAttemptModel(conn sqlx.SqlConn) MerchantTonRefundAttemptModel {
	return &customMerchantTonRefundAttemptModel{
		defaultMerchantTonRefundAttemptModel: newMerchantTonRefundAttemptModel(conn),
	}
}

func (m *customMerchantTonRefundAttemptModel) withSession(session sqlx.Session) MerchantTonRefundAttemptModel {
	return NewMerchantTonRefundAttemptModel(sqlx.NewSqlConnFromSession(session))
}
