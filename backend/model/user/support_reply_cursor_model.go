package user

import (
	"context"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

var _ SupportReplyCursorModel = (*customSupportReplyCursorModel)(nil)

type (
	// SupportReplyCursorModel is an interface to be customized, add more methods here,
	// and implement the added methods in customSupportReplyCursorModel.
	SupportReplyCursorModel interface {
		supportReplyCursorModel
		Advance(ctx context.Context, project string, userID, replyIdx int64) error
	}

	customSupportReplyCursorModel struct {
		*defaultSupportReplyCursorModel
	}
)

// NewSupportReplyCursorModel returns a model for the database table.
func NewSupportReplyCursorModel(conn sqlx.SqlConn) SupportReplyCursorModel {
	return &customSupportReplyCursorModel{
		defaultSupportReplyCursorModel: newSupportReplyCursorModel(conn),
	}
}

// Advance is idempotent when Echo retries or delivers older replies out of order.
func (m *customSupportReplyCursorModel) Advance(ctx context.Context, project string, userID, replyIdx int64) error {
	_, err := m.conn.ExecCtx(ctx, `INSERT INTO support_reply_cursor (project_idx,user_id,latest_reply_idx) VALUES (?,?,?)
 ON DUPLICATE KEY UPDATE latest_reply_idx=GREATEST(latest_reply_idx,?)`, project, userID, replyIdx, replyIdx)
	return err
}
