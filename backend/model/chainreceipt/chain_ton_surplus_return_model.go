package chainreceipt

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ ChainTonSurplusReturnModel = (*customChainTonSurplusReturnModel)(nil)

type (
	// ChainTonSurplusReturnModel is an interface to be customized, add more methods here,
	// and implement the added methods in customChainTonSurplusReturnModel.
	ChainTonSurplusReturnModel interface {
		chainTonSurplusReturnModel
		withSession(session sqlx.Session) ChainTonSurplusReturnModel
	}

	customChainTonSurplusReturnModel struct {
		*defaultChainTonSurplusReturnModel
	}
)

// NewChainTonSurplusReturnModel returns a model for the database table.
func NewChainTonSurplusReturnModel(conn sqlx.SqlConn) ChainTonSurplusReturnModel {
	return &customChainTonSurplusReturnModel{
		defaultChainTonSurplusReturnModel: newChainTonSurplusReturnModel(conn),
	}
}

func (m *customChainTonSurplusReturnModel) withSession(session sqlx.Session) ChainTonSurplusReturnModel {
	return NewChainTonSurplusReturnModel(sqlx.NewSqlConnFromSession(session))
}
