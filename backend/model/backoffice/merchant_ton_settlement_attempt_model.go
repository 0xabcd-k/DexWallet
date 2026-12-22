package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantTonSettlementAttemptModel = (*customMerchantTonSettlementAttemptModel)(nil)

type (
	// MerchantTonSettlementAttemptModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantTonSettlementAttemptModel.
	MerchantTonSettlementAttemptModel interface {
		merchantTonSettlementAttemptModel
		withSession(session sqlx.Session) MerchantTonSettlementAttemptModel
	}

	customMerchantTonSettlementAttemptModel struct {
		*defaultMerchantTonSettlementAttemptModel
	}
)

// NewMerchantTonSettlementAttemptModel returns a model for the database table.
func NewMerchantTonSettlementAttemptModel(conn sqlx.SqlConn) MerchantTonSettlementAttemptModel {
	return &customMerchantTonSettlementAttemptModel{
		defaultMerchantTonSettlementAttemptModel: newMerchantTonSettlementAttemptModel(conn),
	}
}

func (m *customMerchantTonSettlementAttemptModel) withSession(session sqlx.Session) MerchantTonSettlementAttemptModel {
	return NewMerchantTonSettlementAttemptModel(sqlx.NewSqlConnFromSession(session))
}
