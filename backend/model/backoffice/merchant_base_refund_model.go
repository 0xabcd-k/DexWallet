package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantBaseRefundModel = (*customMerchantBaseRefundModel)(nil)

type (
	// MerchantBaseRefundModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantBaseRefundModel.
	MerchantBaseRefundModel interface {
		merchantBaseRefundModel
		withSession(session sqlx.Session) MerchantBaseRefundModel
	}

	customMerchantBaseRefundModel struct {
		*defaultMerchantBaseRefundModel
	}
)

// NewMerchantBaseRefundModel returns a model for the database table.
func NewMerchantBaseRefundModel(conn sqlx.SqlConn) MerchantBaseRefundModel {
	return &customMerchantBaseRefundModel{
		defaultMerchantBaseRefundModel: newMerchantBaseRefundModel(conn),
	}
}

func (m *customMerchantBaseRefundModel) withSession(session sqlx.Session) MerchantBaseRefundModel {
	return NewMerchantBaseRefundModel(sqlx.NewSqlConnFromSession(session))
}
