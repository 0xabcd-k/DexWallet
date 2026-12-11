package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

const (
	CombinedSolAccepted = "accepted"
	CombinedSolSettled  = "settled"
	CombinedSolFailed   = "failed"
)

var _ MerchantCombinedSolQuoteModel = (*customMerchantCombinedSolQuoteModel)(nil)

type (
	// MerchantCombinedSolQuoteModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantCombinedSolQuoteModel.
	MerchantCombinedSolQuoteModel interface {
		merchantCombinedSolQuoteModel
		withSession(session sqlx.Session) MerchantCombinedSolQuoteModel
	}

	customMerchantCombinedSolQuoteModel struct {
		*defaultMerchantCombinedSolQuoteModel
	}
)

// NewMerchantCombinedSolQuoteModel returns a model for the database table.
func NewMerchantCombinedSolQuoteModel(conn sqlx.SqlConn) MerchantCombinedSolQuoteModel {
	return &customMerchantCombinedSolQuoteModel{
		defaultMerchantCombinedSolQuoteModel: newMerchantCombinedSolQuoteModel(conn),
	}
}

func (m *customMerchantCombinedSolQuoteModel) withSession(session sqlx.Session) MerchantCombinedSolQuoteModel {
	return NewMerchantCombinedSolQuoteModel(sqlx.NewSqlConnFromSession(session))
}
