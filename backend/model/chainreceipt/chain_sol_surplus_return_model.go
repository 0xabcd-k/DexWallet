package chainreceipt

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ ChainSolSurplusReturnModel = (*customChainSolSurplusReturnModel)(nil)

type (
	// ChainSolSurplusReturnModel is an interface to be customized, add more methods here,
	// and implement the added methods in customChainSolSurplusReturnModel.
	ChainSolSurplusReturnModel interface {
		chainSolSurplusReturnModel
		withSession(session sqlx.Session) ChainSolSurplusReturnModel
	}

	customChainSolSurplusReturnModel struct {
		*defaultChainSolSurplusReturnModel
	}
)

// NewChainSolSurplusReturnModel returns a model for the database table.
func NewChainSolSurplusReturnModel(conn sqlx.SqlConn) ChainSolSurplusReturnModel {
	return &customChainSolSurplusReturnModel{
		defaultChainSolSurplusReturnModel: newChainSolSurplusReturnModel(conn),
	}
}

func (m *customChainSolSurplusReturnModel) withSession(session sqlx.Session) ChainSolSurplusReturnModel {
	return NewChainSolSurplusReturnModel(sqlx.NewSqlConnFromSession(session))
}
