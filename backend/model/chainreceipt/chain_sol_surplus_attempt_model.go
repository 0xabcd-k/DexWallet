package chainreceipt

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ ChainSolSurplusAttemptModel = (*customChainSolSurplusAttemptModel)(nil)

type (
	// ChainSolSurplusAttemptModel is an interface to be customized, add more methods here,
	// and implement the added methods in customChainSolSurplusAttemptModel.
	ChainSolSurplusAttemptModel interface {
		chainSolSurplusAttemptModel
		withSession(session sqlx.Session) ChainSolSurplusAttemptModel
	}

	customChainSolSurplusAttemptModel struct {
		*defaultChainSolSurplusAttemptModel
	}
)

// NewChainSolSurplusAttemptModel returns a model for the database table.
func NewChainSolSurplusAttemptModel(conn sqlx.SqlConn) ChainSolSurplusAttemptModel {
	return &customChainSolSurplusAttemptModel{
		defaultChainSolSurplusAttemptModel: newChainSolSurplusAttemptModel(conn),
	}
}

func (m *customChainSolSurplusAttemptModel) withSession(session sqlx.Session) ChainSolSurplusAttemptModel {
	return NewChainSolSurplusAttemptModel(sqlx.NewSqlConnFromSession(session))
}
