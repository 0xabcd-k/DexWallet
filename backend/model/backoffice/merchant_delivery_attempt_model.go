package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantDeliveryAttemptModel = (*customMerchantDeliveryAttemptModel)(nil)

type (
	// MerchantDeliveryAttemptModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantDeliveryAttemptModel.
	MerchantDeliveryAttemptModel interface {
		merchantDeliveryAttemptModel
		withSession(session sqlx.Session) MerchantDeliveryAttemptModel
	}

	customMerchantDeliveryAttemptModel struct {
		*defaultMerchantDeliveryAttemptModel
	}
)

// NewMerchantDeliveryAttemptModel returns a model for the database table.
func NewMerchantDeliveryAttemptModel(conn sqlx.SqlConn) MerchantDeliveryAttemptModel {
	return &customMerchantDeliveryAttemptModel{
		defaultMerchantDeliveryAttemptModel: newMerchantDeliveryAttemptModel(conn),
	}
}

func (m *customMerchantDeliveryAttemptModel) withSession(session sqlx.Session) MerchantDeliveryAttemptModel {
	return NewMerchantDeliveryAttemptModel(sqlx.NewSqlConnFromSession(session))
}
