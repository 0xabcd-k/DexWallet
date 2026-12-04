package chainassets

import (
	"context"
	"database/sql"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
)

func TestSkippedTONRelayReturnsPhysicalFeeWithoutCreditOrRecoveryAmount(t *testing.T) {
	order := &deposit.TonOrder{TonDepositOrder: &model.TonDepositOrder{
		State: deposit.TonReview, ExecutionFailed: 1,
		ActualFeeNano: sql.NullInt64{Int64: 410000, Valid: true}, PlatformStorageNano: sql.NullInt64{Int64: 12, Valid: true},
	}}
	data := tonOrderResponse(context.Background(), order).Data
	if data.State != deposit.TonReview || data.ActualFeeNano != "410000" || data.ReceiveTxHash != "" || data.CreditedUsd != "" || data.RecoverableFeeNano != "" || data.PlatformStorageNano != "" {
		t.Fatalf("unexpected TON review receipt: %+v", data)
	}
}
