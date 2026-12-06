package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantTonFeeQuoteModel = (*customMerchantTonFeeQuoteModel)(nil)

type (
	// MerchantTonFeeQuoteModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantTonFeeQuoteModel.
	MerchantTonFeeQuoteModel interface {
		merchantTonFeeQuoteModel
		withSession(session sqlx.Session) MerchantTonFeeQuoteModel
	}

	customMerchantTonFeeQuoteModel struct {
		*defaultMerchantTonFeeQuoteModel
	}
)

// NewMerchantTonFeeQuoteModel returns a model for the database table.
func NewMerchantTonFeeQuoteModel(conn sqlx.SqlConn) MerchantTonFeeQuoteModel {
	return &customMerchantTonFeeQuoteModel{
		defaultMerchantTonFeeQuoteModel: newMerchantTonFeeQuoteModel(conn),
	}
}

func (m *customMerchantTonFeeQuoteModel) withSession(session sqlx.Session) MerchantTonFeeQuoteModel {
	return NewMerchantTonFeeQuoteModel(sqlx.NewSqlConnFromSession(session))
}
