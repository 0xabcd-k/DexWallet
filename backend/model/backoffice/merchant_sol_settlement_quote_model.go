package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantSolSettlementQuoteModel = (*customMerchantSolSettlementQuoteModel)(nil)

type (
	// MerchantSolSettlementQuoteModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantSolSettlementQuoteModel.
	MerchantSolSettlementQuoteModel interface {
		merchantSolSettlementQuoteModel
		withSession(session sqlx.Session) MerchantSolSettlementQuoteModel
	}

	customMerchantSolSettlementQuoteModel struct {
		*defaultMerchantSolSettlementQuoteModel
	}
)

// NewMerchantSolSettlementQuoteModel returns a model for the database table.
func NewMerchantSolSettlementQuoteModel(conn sqlx.SqlConn) MerchantSolSettlementQuoteModel {
	return &customMerchantSolSettlementQuoteModel{
		defaultMerchantSolSettlementQuoteModel: newMerchantSolSettlementQuoteModel(conn),
	}
}

func (m *customMerchantSolSettlementQuoteModel) withSession(session sqlx.Session) MerchantSolSettlementQuoteModel {
	return NewMerchantSolSettlementQuoteModel(sqlx.NewSqlConnFromSession(session))
}
