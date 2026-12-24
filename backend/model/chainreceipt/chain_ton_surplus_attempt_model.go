package chainreceipt

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ ChainTonSurplusAttemptModel = (*customChainTonSurplusAttemptModel)(nil)

type (
	// ChainTonSurplusAttemptModel is an interface to be customized, add more methods here,
	// and implement the added methods in customChainTonSurplusAttemptModel.
	ChainTonSurplusAttemptModel interface {
		chainTonSurplusAttemptModel
		withSession(session sqlx.Session) ChainTonSurplusAttemptModel
	}

	customChainTonSurplusAttemptModel struct {
		*defaultChainTonSurplusAttemptModel
	}
)

// NewChainTonSurplusAttemptModel returns a model for the database table.
func NewChainTonSurplusAttemptModel(conn sqlx.SqlConn) ChainTonSurplusAttemptModel {
	return &customChainTonSurplusAttemptModel{
		defaultChainTonSurplusAttemptModel: newChainTonSurplusAttemptModel(conn),
	}
}

func (m *customChainTonSurplusAttemptModel) withSession(session sqlx.Session) ChainTonSurplusAttemptModel {
	return NewChainTonSurplusAttemptModel(sqlx.NewSqlConnFromSession(session))
}
