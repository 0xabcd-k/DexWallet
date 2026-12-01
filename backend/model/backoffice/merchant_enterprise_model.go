package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantEnterpriseModel = (*customMerchantEnterpriseModel)(nil)

type (
	// MerchantEnterpriseModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantEnterpriseModel.
	MerchantEnterpriseModel interface {
		merchantEnterpriseModel
		withSession(session sqlx.Session) MerchantEnterpriseModel
	}

	customMerchantEnterpriseModel struct {
		*defaultMerchantEnterpriseModel
	}
)

// NewMerchantEnterpriseModel returns a model for the database table.
func NewMerchantEnterpriseModel(conn sqlx.SqlConn) MerchantEnterpriseModel {
	return &customMerchantEnterpriseModel{
		defaultMerchantEnterpriseModel: newMerchantEnterpriseModel(conn),
	}
}

func (m *customMerchantEnterpriseModel) withSession(session sqlx.Session) MerchantEnterpriseModel {
	return NewMerchantEnterpriseModel(sqlx.NewSqlConnFromSession(session))
}
