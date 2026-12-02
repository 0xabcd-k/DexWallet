package deposit

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Confirmed merchant credit and the outstanding same-token change commit together.
// Each attempt gets one durable payout. A successor requires a verified final revert.
func (s *BaseExecution) MerchantChange(ctx context.Context, idx, order string, chain *chainassets.Service, send *chainsend.Base, maxFee *big.Int, key *ecdsa.PrivateKey) (*model.BasePayout, error) {
	var due struct {
		Atoms    string `db:"refund_atoms"`
		Attempt  int    `db:"refund_attempt"`
		Snapshot string `db:"snapshot_json"`
	}
	err := s.conn.QueryRowCtx(ctx, &due, `SELECT b.refund_atoms,b.refund_attempt,q.snapshot_json FROM merchant_base_payment b JOIN deposit_quote_confirmation q USING(quote_idx) JOIN base_deposit_order o USING(quote_idx) WHERE b.quote_idx=? AND o.state=?`, idx, BaseCredited)
	if err != nil {
		return nil, err
	}
	var q chainassets.DepositPreview
	if err = json.Unmarshal([]byte(due.Snapshot), &q); err != nil {
		return nil, err
	}
	if q.QuoteIdx != idx || q.MerchantOrderIdx == "" || q.MerchantOrderIdx != order {
		return nil, errors.New("refund merchant order mismatch")
	}
	if _, err = q.MerchantBasePayment(); err != nil {
		return nil, err
	}
	atoms, ok := new(big.Int).SetString(due.Atoms, 10)
	if !ok || atoms.Sign() < 0 {
		return nil, errors.New("invalid merchant change")
	}
	if atoms.Sign() == 0 {
		return nil, nil
	}
	payment := chainsend.BaseTransfer{AssetID: q.AssetID, Recipient: q.WalletAddress, WeiAmount: "0", TokenAtoms: atoms.String()}
	if q.AssetID == chainassets.BaseSepoliaETH {
		payment.WeiAmount = atoms.String()
		payment.TokenAtoms = ""
	}
	attempt := due.Attempt
	request := func(n int) string { return fmt.Sprintf("%s%s:%d", chainsend.MerchantChangePrefix, idx, n) }
	prior, err := send.Find(ctx, request(attempt))
	if err == nil && (!strings.EqualFold(prior.Sender, q.FeePayer) || !strings.EqualFold(prior.Recipient, q.WalletAddress) || prior.AssetId != payment.AssetID || prior.TokenAtoms != payment.TokenAtoms || prior.WeiAmount != payment.WeiAmount) {
		return nil, errors.New("saved change differs from original merchant settlement")
	}
	if err == nil && prior.State != chainsend.BaseFailed {
		return send.Step(ctx, request(attempt))
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if prior != nil {
		if q.BasePaymentCapUSD != "" && prior.MerchantCostDecision == "" {
			return prior, errors.New("final refund failure awaits fee attribution")
		}
		attempt++
	}
	if key == nil {
		return nil, errors.New("outstanding merchant change needs platform signature")
	}
	if q.BasePaymentCapUSD != "" {
		if maxFee == nil || maxFee.Sign() <= 0 {
			return nil, errors.New("explicit change fee limit required")
		}
		err = s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
			g, e := lockBaseGrant(ctx, tx, q, BaseGasChange)
			if e != nil {
				return e
			}
			if g.Outcome != "" || g.remaining().Sign() <= 0 {
				return errors.New("refund fee authorization exhausted; original change remains due")
			}
			maxFee = minWei(maxFee, g.remaining())
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	envelope, expiry, err := chain.MerchantBaseChangeEnvelope(ctx, q.AssetID, q.FeePayer, q.WalletAddress, atoms, maxFee)
	if err != nil {
		return nil, err
	}
	dest, err := chainassets.NormalizeBaseAddress(q.WalletAddress)
	if err != nil {
		return nil, err
	}
	payment.Recipient = dest
	signing := chainsend.BaseWithdrawalSigning{BaseTransfer: payment, Sender: q.FeePayer, Nonce: envelope.Nonce, GasLimit: envelope.Gas, MaxFeePerGas: decimal.NewFromBigInt(envelope.GasFeeCap, 0), PriorityFeePerGas: decimal.NewFromBigInt(envelope.GasTipCap, 0), ExpiresAt: expiry}
	err = s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var current int
		if err := tx.QueryRowCtx(ctx, &current, "SELECT refund_attempt FROM merchant_base_payment WHERE quote_idx=? FOR UPDATE", idx); err != nil {
			return err
		}
		if current != due.Attempt {
			return nil
		}
		var exists bool
		if err := tx.QueryRowCtx(ctx, &exists, "SELECT EXISTS(SELECT 1 FROM base_payout WHERE request_key=?)", request(attempt)); err != nil || exists {
			return err
		}
		if q.BasePaymentCapUSD != "" {
			g, e := lockBaseGrant(ctx, tx, q, BaseGasChange)
			if e != nil {
				return e
			}
			if g.Outcome != "" || g.remaining().Cmp(maxFee) < 0 {
				return errors.New("Base change authorization altered")
			}
		}
		payoutID, _, err := send.InsertMerchantChange(ctx, tx, request(attempt), signing, key)
		if err != nil {
			return err
		}
		if q.BasePaymentCapUSD != "" {
			if _, err = tx.ExecCtx(ctx, "UPDATE base_payout SET merchant_budget_wei=? WHERE id=?", maxFee.String(), payoutID); err != nil {
				return err
			}
		}
		_, err = tx.ExecCtx(ctx, "UPDATE merchant_base_payment SET refund_attempt=? WHERE quote_idx=?", attempt, idx)
		return err
	})
	if err != nil {
		return nil, err
	}
	return send.Find(ctx, request(attempt))
}
