package chainreceipt

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ ChainSolSurplusConsentModel = (*customChainSolSurplusConsentModel)(nil)

type (
	// ChainSolSurplusConsentModel is an interface to be customized, add more methods here,
	// and implement the added methods in customChainSolSurplusConsentModel.
	ChainSolSurplusConsentModel interface {
		chainSolSurplusConsentModel
		withSession(session sqlx.Session) ChainSolSurplusConsentModel
	}

	customChainSolSurplusConsentModel struct {
		*defaultChainSolSurplusConsentModel
	}
)

// NewChainSolSurplusConsentModel returns a model for the database table.
func NewChainSolSurplusConsentModel(conn sqlx.SqlConn) ChainSolSurplusConsentModel {
	return &customChainSolSurplusConsentModel{
		defaultChainSolSurplusConsentModel: newChainSolSurplusConsentModel(conn),
	}
}

func (m *customChainSolSurplusConsentModel) withSession(session sqlx.Session) ChainSolSurplusConsentModel {
	return NewChainSolSurplusConsentModel(sqlx.NewSqlConnFromSession(session))
}
