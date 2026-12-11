package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantCombinedSolReturnModel = (*customMerchantCombinedSolReturnModel)(nil)

type (
	// MerchantCombinedSolReturnModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantCombinedSolReturnModel.
	MerchantCombinedSolReturnModel interface {
		merchantCombinedSolReturnModel
		withSession(session sqlx.Session) MerchantCombinedSolReturnModel
	}

	customMerchantCombinedSolReturnModel struct {
		*defaultMerchantCombinedSolReturnModel
	}
)

// NewMerchantCombinedSolReturnModel returns a model for the database table.
func NewMerchantCombinedSolReturnModel(conn sqlx.SqlConn) MerchantCombinedSolReturnModel {
	return &customMerchantCombinedSolReturnModel{
		defaultMerchantCombinedSolReturnModel: newMerchantCombinedSolReturnModel(conn),
	}
}

func (m *customMerchantCombinedSolReturnModel) withSession(session sqlx.Session) MerchantCombinedSolReturnModel {
	return NewMerchantCombinedSolReturnModel(sqlx.NewSqlConnFromSession(session))
}

const (
	CombinedReturnVerified       = "verified"
	CombinedReturnSourceReview   = "source_review"
	CombinedReturnTimingReview   = "timing_review"
	CombinedReturnTransferReview = "transfer_review"
	CombinedReturnPlatform       = "platform"
	CombinedReturnPayer          = "payer"
)
