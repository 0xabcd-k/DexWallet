package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantTonRefundModel = (*customMerchantTonRefundModel)(nil)

type (
	// MerchantTonRefundModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantTonRefundModel.
	MerchantTonRefundModel interface {
		merchantTonRefundModel
		withSession(session sqlx.Session) MerchantTonRefundModel
	}

	customMerchantTonRefundModel struct {
		*defaultMerchantTonRefundModel
	}
)

// NewMerchantTonRefundModel returns a model for the database table.
func NewMerchantTonRefundModel(conn sqlx.SqlConn) MerchantTonRefundModel {
	return &customMerchantTonRefundModel{
		defaultMerchantTonRefundModel: newMerchantTonRefundModel(conn),
	}
}

func (m *customMerchantTonRefundModel) withSession(session sqlx.Session) MerchantTonRefundModel {
	return NewMerchantTonRefundModel(sqlx.NewSqlConnFromSession(session))
}
