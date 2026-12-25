package chainreceipt

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ ChainReceiptShortfallModel = (*customChainReceiptShortfallModel)(nil)

type (
	// ChainReceiptShortfallModel is an interface to be customized, add more methods here,
	// and implement the added methods in customChainReceiptShortfallModel.
	ChainReceiptShortfallModel interface {
		chainReceiptShortfallModel
		withSession(session sqlx.Session) ChainReceiptShortfallModel
	}

	customChainReceiptShortfallModel struct {
		*defaultChainReceiptShortfallModel
	}
)

// NewChainReceiptShortfallModel returns a model for the database table.
func NewChainReceiptShortfallModel(conn sqlx.SqlConn) ChainReceiptShortfallModel {
	return &customChainReceiptShortfallModel{
		defaultChainReceiptShortfallModel: newChainReceiptShortfallModel(conn),
	}
}

func (m *customChainReceiptShortfallModel) withSession(session sqlx.Session) ChainReceiptShortfallModel {
	return NewChainReceiptShortfallModel(sqlx.NewSqlConnFromSession(session))
}
