package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantSolReturnAttemptModel = (*customMerchantSolReturnAttemptModel)(nil)

type (
	// MerchantSolReturnAttemptModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantSolReturnAttemptModel.
	MerchantSolReturnAttemptModel interface {
		merchantSolReturnAttemptModel
		withSession(session sqlx.Session) MerchantSolReturnAttemptModel
	}

	customMerchantSolReturnAttemptModel struct {
		*defaultMerchantSolReturnAttemptModel
	}
)

// NewMerchantSolReturnAttemptModel returns a model for the database table.
func NewMerchantSolReturnAttemptModel(conn sqlx.SqlConn) MerchantSolReturnAttemptModel {
	return &customMerchantSolReturnAttemptModel{
		defaultMerchantSolReturnAttemptModel: newMerchantSolReturnAttemptModel(conn),
	}
}

func (m *customMerchantSolReturnAttemptModel) withSession(session sqlx.Session) MerchantSolReturnAttemptModel {
	return NewMerchantSolReturnAttemptModel(sqlx.NewSqlConnFromSession(session))
}
