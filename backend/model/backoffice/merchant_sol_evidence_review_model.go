package backoffice

import "github.com/zeromicro/go-zero/core/stores/sqlx"

var _ MerchantSolEvidenceReviewModel = (*customMerchantSolEvidenceReviewModel)(nil)

type (
	// MerchantSolEvidenceReviewModel is an interface to be customized, add more methods here,
	// and implement the added methods in customMerchantSolEvidenceReviewModel.
	MerchantSolEvidenceReviewModel interface {
		merchantSolEvidenceReviewModel
		withSession(session sqlx.Session) MerchantSolEvidenceReviewModel
	}

	customMerchantSolEvidenceReviewModel struct {
		*defaultMerchantSolEvidenceReviewModel
	}
)

// NewMerchantSolEvidenceReviewModel returns a model for the database table.
func NewMerchantSolEvidenceReviewModel(conn sqlx.SqlConn) MerchantSolEvidenceReviewModel {
	return &customMerchantSolEvidenceReviewModel{
		defaultMerchantSolEvidenceReviewModel: newMerchantSolEvidenceReviewModel(conn),
	}
}

func (m *customMerchantSolEvidenceReviewModel) withSession(session sqlx.Session) MerchantSolEvidenceReviewModel {
	return NewMerchantSolEvidenceReviewModel(sqlx.NewSqlConnFromSession(session))
}
