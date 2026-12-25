package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ TreasuryMoveModel = (*customTreasuryMoveModel)(nil)

type (
	// TreasuryMoveModel is an interface to be customized, add more methods here,
	// and implement the added methods in customTreasuryMoveModel.
	TreasuryMoveModel interface {
		treasuryMoveModel
		withSession(session sqlx.Session) TreasuryMoveModel
	}

	customTreasuryMoveModel struct {
		*defaultTreasuryMoveModel
	}
)

// NewTreasuryMoveModel returns a model for the database table.
func NewTreasuryMoveModel(conn sqlx.SqlConn) TreasuryMoveModel {
	return &customTreasuryMoveModel{
		defaultTreasuryMoveModel: newTreasuryMoveModel(conn),
	}
}

func (m *customTreasuryMoveModel) withSession(session sqlx.Session) TreasuryMoveModel {
	return NewTreasuryMoveModel(sqlx.NewSqlConnFromSession(session))
}
