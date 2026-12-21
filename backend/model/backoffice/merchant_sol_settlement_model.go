package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantSolSettlementModel = (*customMerchantSolSettlementModel)(nil)

type (
	// MerchantSolSettlementModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantSolSettlementModel.
	MerchantSolSettlementModel interface {
		merchantSolSettlementModel
		withSession(session sqlx.Session) MerchantSolSettlementModel
	}

	customMerchantSolSettlementModel struct {
		*defaultMerchantSolSettlementModel
	}
)

// NewMerchantSolSettlementModel returns a model for the database table.
func NewMerchantSolSettlementModel(conn sqlx.SqlConn) MerchantSolSettlementModel {
	return &customMerchantSolSettlementModel{
		defaultMerchantSolSettlementModel: newMerchantSolSettlementModel(conn),
	}
}

func (m *customMerchantSolSettlementModel) withSession(session sqlx.Session) MerchantSolSettlementModel {
	return NewMerchantSolSettlementModel(sqlx.NewSqlConnFromSession(session))
}
