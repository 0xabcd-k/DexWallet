package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

const CombinedReturnOwnershipReview = "ownership_review"

var _ MerchantCombinedBaseReturnModel = (*customMerchantCombinedBaseReturnModel)(nil)

type (
	// MerchantCombinedBaseReturnModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantCombinedBaseReturnModel.
	MerchantCombinedBaseReturnModel interface {
		merchantCombinedBaseReturnModel
		withSession(session sqlx.Session) MerchantCombinedBaseReturnModel
	}

	customMerchantCombinedBaseReturnModel struct {
		*defaultMerchantCombinedBaseReturnModel
	}
)

// NewMerchantCombinedBaseReturnModel returns a model for the database table.
func NewMerchantCombinedBaseReturnModel(conn sqlx.SqlConn) MerchantCombinedBaseReturnModel {
	return &customMerchantCombinedBaseReturnModel{
		defaultMerchantCombinedBaseReturnModel: newMerchantCombinedBaseReturnModel(conn),
	}
}

func (m *customMerchantCombinedBaseReturnModel) withSession(session sqlx.Session) MerchantCombinedBaseReturnModel {
	return NewMerchantCombinedBaseReturnModel(sqlx.NewSqlConnFromSession(session))
}
