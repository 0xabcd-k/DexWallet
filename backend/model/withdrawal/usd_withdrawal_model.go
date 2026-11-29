package withdrawal

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ UsdWithdrawalModel = (*customUsdWithdrawalModel)(nil)

type (
	// UsdWithdrawalModel is an interface to be customized, add more methods here,
	// and implement the added methods in customUsdWithdrawalModel.
	UsdWithdrawalModel interface {
		usdWithdrawalModel
		withSession(session sqlx.Session) UsdWithdrawalModel
	}

	customUsdWithdrawalModel struct {
		*defaultUsdWithdrawalModel
	}
)

// NewUsdWithdrawalModel returns a model for the database table.
func NewUsdWithdrawalModel(conn sqlx.SqlConn) UsdWithdrawalModel {
	return &customUsdWithdrawalModel{
		defaultUsdWithdrawalModel: newUsdWithdrawalModel(conn),
	}
}

func (m *customUsdWithdrawalModel) withSession(session sqlx.Session) UsdWithdrawalModel {
	return NewUsdWithdrawalModel(sqlx.NewSqlConnFromSession(session))
}
