package deposit

import (
	"context"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

var _ TronDepositOrderModel = (*customTronDepositOrderModel)(nil)

type (
	// TronDepositOrderModel is an interface to be customized, add more methods here,
	// and implement the added methods in customTronDepositOrderModel.
	TronDepositOrderModel interface {
		tronDepositOrderModel
		ListBeneficiaryPayments(context.Context, int64, string, []string, int) ([]BeneficiaryPayment, error)
		withSession(session sqlx.Session) TronDepositOrderModel
	}

	customTronDepositOrderModel struct {
		*defaultTronDepositOrderModel
	}
)

// NewTronDepositOrderModel returns a model for the database table.
func NewTronDepositOrderModel(conn sqlx.SqlConn) TronDepositOrderModel {
	return &customTronDepositOrderModel{
		defaultTronDepositOrderModel: newTronDepositOrderModel(conn),
	}
}

func (m *customTronDepositOrderModel) withSession(session sqlx.Session) TronDepositOrderModel {
	return NewTronDepositOrderModel(sqlx.NewSqlConnFromSession(session))
}

func (m *customTronDepositOrderModel) ListBeneficiaryPayments(ctx context.Context, payer int64, before string, assets []string, limit int) ([]BeneficiaryPayment, error) {
	return listBeneficiaryPayments(ctx, m.conn, m.table, "o.asset_id", payer, before, assets, limit)
}
