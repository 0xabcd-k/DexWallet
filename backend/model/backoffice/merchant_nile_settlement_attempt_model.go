package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantNileSettlementAttemptModel = (*customMerchantNileSettlementAttemptModel)(nil)

type (
	// MerchantNileSettlementAttemptModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantNileSettlementAttemptModel.
	MerchantNileSettlementAttemptModel interface {
		merchantNileSettlementAttemptModel
		withSession(session sqlx.Session) MerchantNileSettlementAttemptModel
	}

	customMerchantNileSettlementAttemptModel struct {
		*defaultMerchantNileSettlementAttemptModel
	}
)

// NewMerchantNileSettlementAttemptModel returns a model for the database table.
func NewMerchantNileSettlementAttemptModel(conn sqlx.SqlConn) MerchantNileSettlementAttemptModel {
	return &customMerchantNileSettlementAttemptModel{
		defaultMerchantNileSettlementAttemptModel: newMerchantNileSettlementAttemptModel(conn),
	}
}

func (m *customMerchantNileSettlementAttemptModel) withSession(session sqlx.Session) MerchantNileSettlementAttemptModel {
	return NewMerchantNileSettlementAttemptModel(sqlx.NewSqlConnFromSession(session))
}
