package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantSettlementAddressModel = (*customMerchantSettlementAddressModel)(nil)

type (
	// MerchantSettlementAddressModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantSettlementAddressModel.
	MerchantSettlementAddressModel interface {
		merchantSettlementAddressModel
		withSession(session sqlx.Session) MerchantSettlementAddressModel
	}

	customMerchantSettlementAddressModel struct {
		*defaultMerchantSettlementAddressModel
	}
)

// NewMerchantSettlementAddressModel returns a model for the database table.
func NewMerchantSettlementAddressModel(conn sqlx.SqlConn) MerchantSettlementAddressModel {
	return &customMerchantSettlementAddressModel{
		defaultMerchantSettlementAddressModel: newMerchantSettlementAddressModel(conn),
	}
}

func (m *customMerchantSettlementAddressModel) withSession(session sqlx.Session) MerchantSettlementAddressModel {
	return NewMerchantSettlementAddressModel(sqlx.NewSqlConnFromSession(session))
}
