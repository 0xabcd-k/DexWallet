package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantSolSettlementAttemptModel = (*customMerchantSolSettlementAttemptModel)(nil)

type (
	// MerchantSolSettlementAttemptModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantSolSettlementAttemptModel.
	MerchantSolSettlementAttemptModel interface {
		merchantSolSettlementAttemptModel
		withSession(session sqlx.Session) MerchantSolSettlementAttemptModel
	}

	customMerchantSolSettlementAttemptModel struct {
		*defaultMerchantSolSettlementAttemptModel
	}
)

// NewMerchantSolSettlementAttemptModel returns a model for the database table.
func NewMerchantSolSettlementAttemptModel(conn sqlx.SqlConn) MerchantSolSettlementAttemptModel {
	return &customMerchantSolSettlementAttemptModel{
		defaultMerchantSolSettlementAttemptModel: newMerchantSolSettlementAttemptModel(conn),
	}
}

func (m *customMerchantSolSettlementAttemptModel) withSession(session sqlx.Session) MerchantSolSettlementAttemptModel {
	return NewMerchantSolSettlementAttemptModel(sqlx.NewSqlConnFromSession(session))
}
