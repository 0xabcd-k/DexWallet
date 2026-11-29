package deposit

import (
	"context"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

var _ BaseDepositOrderModel = (*customBaseDepositOrderModel)(nil)

type (
	// BaseDepositOrderModel is an interface to be customized, add more methods here,
	// and implement the added methods in customBaseDepositOrderModel.
	BaseDepositOrderModel interface {
		baseDepositOrderModel
		ListBeneficiaryPayments(context.Context, int64, string, []string, int) ([]BeneficiaryPayment, error)
		withSession(session sqlx.Session) BaseDepositOrderModel
	}

	customBaseDepositOrderModel struct {
		*defaultBaseDepositOrderModel
	}
)

// NewBaseDepositOrderModel returns a model for the database table.
func NewBaseDepositOrderModel(conn sqlx.SqlConn) BaseDepositOrderModel {
	return &customBaseDepositOrderModel{
		defaultBaseDepositOrderModel: newBaseDepositOrderModel(conn),
	}
}

func (m *customBaseDepositOrderModel) withSession(session sqlx.Session) BaseDepositOrderModel {
	return NewBaseDepositOrderModel(sqlx.NewSqlConnFromSession(session))
}

func (m *customBaseDepositOrderModel) ListBeneficiaryPayments(ctx context.Context, payer int64, before string, assets []string, limit int) ([]BeneficiaryPayment, error) {
	return listBeneficiaryPayments(ctx, m.conn, m.table, "o.asset_id", payer, before, assets, limit)
}
