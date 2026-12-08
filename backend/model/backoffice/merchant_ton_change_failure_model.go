package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantTonChangeFailureModel = (*customMerchantTonChangeFailureModel)(nil)

type (
	// MerchantTonChangeFailureModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantTonChangeFailureModel.
	MerchantTonChangeFailureModel interface {
		merchantTonChangeFailureModel
		withSession(session sqlx.Session) MerchantTonChangeFailureModel
	}

	customMerchantTonChangeFailureModel struct {
		*defaultMerchantTonChangeFailureModel
	}
)

// NewMerchantTonChangeFailureModel returns a model for the database table.
func NewMerchantTonChangeFailureModel(conn sqlx.SqlConn) MerchantTonChangeFailureModel {
	return &customMerchantTonChangeFailureModel{
		defaultMerchantTonChangeFailureModel: newMerchantTonChangeFailureModel(conn),
	}
}

func (m *customMerchantTonChangeFailureModel) withSession(session sqlx.Session) MerchantTonChangeFailureModel {
	return NewMerchantTonChangeFailureModel(sqlx.NewSqlConnFromSession(session))
}
