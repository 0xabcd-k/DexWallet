package chainreceipt

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ ChainSolShortfallModel = (*customChainSolShortfallModel)(nil)

type (
	// ChainSolShortfallModel is an interface to be customized, add more methods here,
	// and implement the added methods in customChainSolShortfallModel.
	ChainSolShortfallModel interface {
		chainSolShortfallModel
		withSession(session sqlx.Session) ChainSolShortfallModel
	}

	customChainSolShortfallModel struct {
		*defaultChainSolShortfallModel
	}
)

// NewChainSolShortfallModel returns a model for the database table.
func NewChainSolShortfallModel(conn sqlx.SqlConn) ChainSolShortfallModel {
	return &customChainSolShortfallModel{
		defaultChainSolShortfallModel: newChainSolShortfallModel(conn),
	}
}

func (m *customChainSolShortfallModel) withSession(session sqlx.Session) ChainSolShortfallModel {
	return NewChainSolShortfallModel(sqlx.NewSqlConnFromSession(session))
}
