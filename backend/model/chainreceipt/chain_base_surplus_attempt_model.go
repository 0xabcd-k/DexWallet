package chainreceipt

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ ChainBaseSurplusAttemptModel = (*customChainBaseSurplusAttemptModel)(nil)

type (
	// ChainBaseSurplusAttemptModel is an interface to be customized, add more methods here,
	// and implement the added methods in customChainBaseSurplusAttemptModel.
	ChainBaseSurplusAttemptModel interface {
		chainBaseSurplusAttemptModel
		withSession(session sqlx.Session) ChainBaseSurplusAttemptModel
	}

	customChainBaseSurplusAttemptModel struct {
		*defaultChainBaseSurplusAttemptModel
	}
)

// NewChainBaseSurplusAttemptModel returns a model for the database table.
func NewChainBaseSurplusAttemptModel(conn sqlx.SqlConn) ChainBaseSurplusAttemptModel {
	return &customChainBaseSurplusAttemptModel{
		defaultChainBaseSurplusAttemptModel: newChainBaseSurplusAttemptModel(conn),
	}
}

func (m *customChainBaseSurplusAttemptModel) withSession(session sqlx.Session) ChainBaseSurplusAttemptModel {
	return NewChainBaseSurplusAttemptModel(sqlx.NewSqlConnFromSession(session))
}
