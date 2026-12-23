package chainreceipt

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ ChainBaseSurplusReturnModel = (*customChainBaseSurplusReturnModel)(nil)

type (
	// ChainBaseSurplusReturnModel is an interface to be customized, add more methods here,
	// and implement the added methods in customChainBaseSurplusReturnModel.
	ChainBaseSurplusReturnModel interface {
		chainBaseSurplusReturnModel
		withSession(session sqlx.Session) ChainBaseSurplusReturnModel
	}

	customChainBaseSurplusReturnModel struct {
		*defaultChainBaseSurplusReturnModel
	}
)

// NewChainBaseSurplusReturnModel returns a model for the database table.
func NewChainBaseSurplusReturnModel(conn sqlx.SqlConn) ChainBaseSurplusReturnModel {
	return &customChainBaseSurplusReturnModel{
		defaultChainBaseSurplusReturnModel: newChainBaseSurplusReturnModel(conn),
	}
}

func (m *customChainBaseSurplusReturnModel) withSession(session sqlx.Session) ChainBaseSurplusReturnModel {
	return NewChainBaseSurplusReturnModel(sqlx.NewSqlConnFromSession(session))
}
