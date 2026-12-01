package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantBaseNonceModel = (*customMerchantBaseNonceModel)(nil)

type (
	// MerchantBaseNonceModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantBaseNonceModel.
	MerchantBaseNonceModel interface {
		merchantBaseNonceModel
		withSession(session sqlx.Session) MerchantBaseNonceModel
	}

	customMerchantBaseNonceModel struct {
		*defaultMerchantBaseNonceModel
	}
)

// NewMerchantBaseNonceModel returns a model for the database table.
func NewMerchantBaseNonceModel(conn sqlx.SqlConn) MerchantBaseNonceModel {
	return &customMerchantBaseNonceModel{
		defaultMerchantBaseNonceModel: newMerchantBaseNonceModel(conn),
	}
}

func (m *customMerchantBaseNonceModel) withSession(session sqlx.Session) MerchantBaseNonceModel {
	return NewMerchantBaseNonceModel(sqlx.NewSqlConnFromSession(session))
}
