package chainreceipt

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ ChainSolSupplementModel = (*customChainSolSupplementModel)(nil)

type (
	// ChainSolSupplementModel is an interface to be customized, add more methods here,
	// and implement the added methods in customChainSolSupplementModel.
	ChainSolSupplementModel interface {
		chainSolSupplementModel
		withSession(session sqlx.Session) ChainSolSupplementModel
	}

	customChainSolSupplementModel struct {
		*defaultChainSolSupplementModel
	}
)

// NewChainSolSupplementModel returns a model for the database table.
func NewChainSolSupplementModel(conn sqlx.SqlConn) ChainSolSupplementModel {
	return &customChainSolSupplementModel{
		defaultChainSolSupplementModel: newChainSolSupplementModel(conn),
	}
}

func (m *customChainSolSupplementModel) withSession(session sqlx.Session) ChainSolSupplementModel {
	return NewChainSolSupplementModel(sqlx.NewSqlConnFromSession(session))
}
