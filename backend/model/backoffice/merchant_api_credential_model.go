package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantApiCredentialModel = (*customMerchantApiCredentialModel)(nil)

type (
	// MerchantApiCredentialModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantApiCredentialModel.
	MerchantApiCredentialModel interface {
		merchantApiCredentialModel
		withSession(session sqlx.Session) MerchantApiCredentialModel
	}

	customMerchantApiCredentialModel struct {
		*defaultMerchantApiCredentialModel
	}
)

// NewMerchantApiCredentialModel returns a model for the database table.
func NewMerchantApiCredentialModel(conn sqlx.SqlConn) MerchantApiCredentialModel {
	return &customMerchantApiCredentialModel{
		defaultMerchantApiCredentialModel: newMerchantApiCredentialModel(conn),
	}
}

func (m *customMerchantApiCredentialModel) withSession(session sqlx.Session) MerchantApiCredentialModel {
	return NewMerchantApiCredentialModel(sqlx.NewSqlConnFromSession(session))
}
