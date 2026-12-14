package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

const (
	CombinedBaseAccepted = "accepted"
	CombinedBaseSettled  = "settled"
	CombinedBaseFailed   = "failed"
	CombinedBaseReleased = "released"
)

var _ MerchantCombinedBaseQuoteModel = (*customMerchantCombinedBaseQuoteModel)(nil)

type (
	// MerchantCombinedBaseQuoteModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantCombinedBaseQuoteModel.
	MerchantCombinedBaseQuoteModel interface {
		merchantCombinedBaseQuoteModel
		withSession(session sqlx.Session) MerchantCombinedBaseQuoteModel
	}

	customMerchantCombinedBaseQuoteModel struct {
		*defaultMerchantCombinedBaseQuoteModel
	}
)

// NewMerchantCombinedBaseQuoteModel returns a model for the database table.
func NewMerchantCombinedBaseQuoteModel(conn sqlx.SqlConn) MerchantCombinedBaseQuoteModel {
	return &customMerchantCombinedBaseQuoteModel{
		defaultMerchantCombinedBaseQuoteModel: newMerchantCombinedBaseQuoteModel(conn),
	}
}

func (m *customMerchantCombinedBaseQuoteModel) withSession(session sqlx.Session) MerchantCombinedBaseQuoteModel {
	return NewMerchantCombinedBaseQuoteModel(sqlx.NewSqlConnFromSession(session))
}
