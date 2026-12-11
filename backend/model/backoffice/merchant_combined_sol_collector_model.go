package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantCombinedSolCollectorModel = (*customMerchantCombinedSolCollectorModel)(nil)

type (
	// MerchantCombinedSolCollectorModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantCombinedSolCollectorModel.
	MerchantCombinedSolCollectorModel interface {
		merchantCombinedSolCollectorModel
		withSession(session sqlx.Session) MerchantCombinedSolCollectorModel
	}

	customMerchantCombinedSolCollectorModel struct {
		*defaultMerchantCombinedSolCollectorModel
	}
)

// NewMerchantCombinedSolCollectorModel returns a model for the database table.
func NewMerchantCombinedSolCollectorModel(conn sqlx.SqlConn) MerchantCombinedSolCollectorModel {
	return &customMerchantCombinedSolCollectorModel{
		defaultMerchantCombinedSolCollectorModel: newMerchantCombinedSolCollectorModel(conn),
	}
}

func (m *customMerchantCombinedSolCollectorModel) withSession(session sqlx.Session) MerchantCombinedSolCollectorModel {
	return NewMerchantCombinedSolCollectorModel(sqlx.NewSqlConnFromSession(session))
}
