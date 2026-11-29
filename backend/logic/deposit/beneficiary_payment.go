package deposit

import (
	"context"
	"errors"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	usermodel "github.com/0xabcd-k/DexWallet/backend/model/user"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Recheck the quoted recipient when admitting a new payment.
func checkDepositBeneficiary(ctx context.Context, conn sqlx.SqlConn, b *chainassets.DepositBeneficiary) error {
	if b == nil {
		return nil
	}
	target, err := usermodel.NewUserModel(conn).FindOne(ctx, b.UserID)
	if errors.Is(err, usermodel.ErrNotFound) || err == nil && target.Status != usermodel.StatusActive {
		return apperror.New(apperror.TransferRecipientUnavailable, nil)
	}
	return err
}

type beneficiaryPaymentReader interface {
	ListBeneficiaryPayments(context.Context, int64, string, []string, int) ([]model.BeneficiaryPayment, error)
}

func beneficiaryPage(ctx context.Context, source beneficiaryPaymentReader, payer int64, before string, assets []string) ([]model.BeneficiaryPayment, string, error) {
	if before != "" && !idxSyntax.MatchString(before) {
		return nil, "", apperror.New(apperror.InvalidArgument, nil)
	}
	const pageSize = 20
	rows, err := source.ListBeneficiaryPayments(ctx, payer, before, assets, pageSize+1)
	if err != nil {
		return nil, "", err
	}
	if len(rows) > pageSize {
		return rows[:pageSize], rows[pageSize-1].QuoteIdx, nil
	}
	return rows, "", nil
}
