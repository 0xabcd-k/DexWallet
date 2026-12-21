package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantBaseSettlementAttemptModel = (*customMerchantBaseSettlementAttemptModel)(nil)

type (
	// MerchantBaseSettlementAttemptModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantBaseSettlementAttemptModel.
	MerchantBaseSettlementAttemptModel interface {
		merchantBaseSettlementAttemptModel
		withSession(session sqlx.Session) MerchantBaseSettlementAttemptModel
	}

	customMerchantBaseSettlementAttemptModel struct {
		*defaultMerchantBaseSettlementAttemptModel
	}
)

// NewMerchantBaseSettlementAttemptModel returns a model for the database table.
func NewMerchantBaseSettlementAttemptModel(conn sqlx.SqlConn) MerchantBaseSettlementAttemptModel {
	return &customMerchantBaseSettlementAttemptModel{
		defaultMerchantBaseSettlementAttemptModel: newMerchantBaseSettlementAttemptModel(conn),
	}
}

func (m *customMerchantBaseSettlementAttemptModel) withSession(session sqlx.Session) MerchantBaseSettlementAttemptModel {
	return NewMerchantBaseSettlementAttemptModel(sqlx.NewSqlConnFromSession(session))
}
