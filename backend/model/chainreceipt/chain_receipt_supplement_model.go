package chainreceipt

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ ChainReceiptSupplementModel = (*customChainReceiptSupplementModel)(nil)

type (
	// ChainReceiptSupplementModel is an interface to be customized, add more methods here,
	// and implement the added methods in customChainReceiptSupplementModel.
	ChainReceiptSupplementModel interface {
		chainReceiptSupplementModel
		withSession(session sqlx.Session) ChainReceiptSupplementModel
	}

	customChainReceiptSupplementModel struct {
		*defaultChainReceiptSupplementModel
	}
)

// NewChainReceiptSupplementModel returns a model for the database table.
func NewChainReceiptSupplementModel(conn sqlx.SqlConn) ChainReceiptSupplementModel {
	return &customChainReceiptSupplementModel{
		defaultChainReceiptSupplementModel: newChainReceiptSupplementModel(conn),
	}
}

func (m *customChainReceiptSupplementModel) withSession(session sqlx.Session) ChainReceiptSupplementModel {
	return NewChainReceiptSupplementModel(sqlx.NewSqlConnFromSession(session))
}
