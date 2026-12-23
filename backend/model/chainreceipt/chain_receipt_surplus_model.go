package chainreceipt

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ ChainReceiptSurplusModel = (*customChainReceiptSurplusModel)(nil)

type (
	// ChainReceiptSurplusModel is an interface to be customized, add more methods here,
	// and implement the added methods in customChainReceiptSurplusModel.
	ChainReceiptSurplusModel interface {
		chainReceiptSurplusModel
		withSession(session sqlx.Session) ChainReceiptSurplusModel
	}

	customChainReceiptSurplusModel struct {
		*defaultChainReceiptSurplusModel
	}
)

// NewChainReceiptSurplusModel returns a model for the database table.
func NewChainReceiptSurplusModel(conn sqlx.SqlConn) ChainReceiptSurplusModel {
	return &customChainReceiptSurplusModel{
		defaultChainReceiptSurplusModel: newChainReceiptSurplusModel(conn),
	}
}

func (m *customChainReceiptSurplusModel) withSession(session sqlx.Session) ChainReceiptSurplusModel {
	return NewChainReceiptSurplusModel(sqlx.NewSqlConnFromSession(session))
}
