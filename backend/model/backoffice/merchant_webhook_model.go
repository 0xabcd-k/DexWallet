package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantWebhookModel = (*customMerchantWebhookModel)(nil)

type (
	// MerchantWebhookModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantWebhookModel.
	MerchantWebhookModel interface {
		merchantWebhookModel
		withSession(session sqlx.Session) MerchantWebhookModel
	}

	customMerchantWebhookModel struct {
		*defaultMerchantWebhookModel
	}
)

// NewMerchantWebhookModel returns a model for the database table.
func NewMerchantWebhookModel(conn sqlx.SqlConn) MerchantWebhookModel {
	return &customMerchantWebhookModel{
		defaultMerchantWebhookModel: newMerchantWebhookModel(conn),
	}
}

func (m *customMerchantWebhookModel) withSession(session sqlx.Session) MerchantWebhookModel {
	return NewMerchantWebhookModel(sqlx.NewSqlConnFromSession(session))
}
