package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantBaseGasGrantModel = (*customMerchantBaseGasGrantModel)(nil)

type (
	// MerchantBaseGasGrantModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantBaseGasGrantModel.
	MerchantBaseGasGrantModel interface {
		merchantBaseGasGrantModel
		withSession(session sqlx.Session) MerchantBaseGasGrantModel
	}

	customMerchantBaseGasGrantModel struct {
		*defaultMerchantBaseGasGrantModel
	}
)

// NewMerchantBaseGasGrantModel returns a model for the database table.
func NewMerchantBaseGasGrantModel(conn sqlx.SqlConn) MerchantBaseGasGrantModel {
	return &customMerchantBaseGasGrantModel{
		defaultMerchantBaseGasGrantModel: newMerchantBaseGasGrantModel(conn),
	}
}

func (m *customMerchantBaseGasGrantModel) withSession(session sqlx.Session) MerchantBaseGasGrantModel {
	return NewMerchantBaseGasGrantModel(sqlx.NewSqlConnFromSession(session))
}
