package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantDeliveryModel = (*customMerchantDeliveryModel)(nil)

type (
	// MerchantDeliveryModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantDeliveryModel.
	MerchantDeliveryModel interface {
		merchantDeliveryModel
		withSession(session sqlx.Session) MerchantDeliveryModel
	}

	customMerchantDeliveryModel struct {
		*defaultMerchantDeliveryModel
	}
)

// NewMerchantDeliveryModel returns a model for the database table.
func NewMerchantDeliveryModel(conn sqlx.SqlConn) MerchantDeliveryModel {
	return &customMerchantDeliveryModel{
		defaultMerchantDeliveryModel: newMerchantDeliveryModel(conn),
	}
}

func (m *customMerchantDeliveryModel) withSession(session sqlx.Session) MerchantDeliveryModel {
	return NewMerchantDeliveryModel(sqlx.NewSqlConnFromSession(session))
}
