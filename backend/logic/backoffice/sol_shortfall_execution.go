package backoffice

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type ShortfallExecutor struct {
	conn   sqlx.SqlConn
	tx     *transaction.Runner
	ledger *account.Service
}

func NewTONTestnetShortfalls(db *sql.DB) *ShortfallExecutor  { return newShortfallExecutor(db) }
func NewDevnetSolShortfalls(db *sql.DB) *ShortfallExecutor   { return newShortfallExecutor(db) }
func NewBaseSepoliaShortfalls(db *sql.DB) *ShortfallExecutor { return newShortfallExecutor(db) }
func newShortfallExecutor(db *sql.DB) *ShortfallExecutor {
	conn := sqlx.NewSqlConnFromDB(db)
	return &ShortfallExecutor{conn, transaction.New(db), account.New(am.NewUserAccountModel(conn))}
}

type SolShortfallNode interface {
	chainreceipt.Source
	CheckSolShortfall(context.Context, []byte, chainassets.SolShortfallTransfer, string, int64) error
	SubmitSolDeposit(context.Context, []byte) error
	ObserveSolShortfall(context.Context, []byte, chainassets.SolShortfallTransfer, int64) (chainassets.SolDepositObservation, error)
}

func shortfallBusiness(network string) account.BusinessType {
	if network == chainassets.TONTestnet {
		return account.BusinessTONShortfallFee
	}
	if network == chainassets.BaseSepolia {
		return account.BusinessBaseShortfallFee
	}
	return account.BusinessSolShortfallFee
}

func checkShortfallHold(ctx context.Context, tx sqlx.Session, h model.ChainReceiptShortfall, fee decimal.Decimal) error {
	if h.HoldId.Valid != fee.IsPositive() {
		return chainreceipt.ErrReceiveMismatch
	}
	if !h.HoldId.Valid {
		return nil
	}
	r, err := am.NewAccountHoldModel(sqlx.NewSqlConnFromSession(tx)).FindForUpdate(ctx, h.HoldId.Int64)
	if err != nil {
		return err
	}
	var owner int64
	if err = tx.QueryRowCtx(ctx, &owner, "SELECT user_id FROM user_account WHERE id=? AND kind=?", r.AccountId, am.KindUSD); err != nil {
		return err
	}
	if r.Status != am.HoldHeld || owner != h.UserId.Int64 || r.BusinessId != h.Id || r.BusinessType != string(shortfallBusiness(h.Network)) || !r.Amount.Equal(fee) {
		return chainreceipt.ErrReceiveMismatch
	}
	return nil
}

func resolveShortfall(ctx context.Context, tx sqlx.Session, ledger *account.Service, h model.ChainReceiptShortfall, v Shortfall, state, bearer string, slot int64, second sql.NullInt64) error {
	_, _, fee, e := v.amounts()
	if e != nil {
		return e
	}
	if e = checkShortfallHold(ctx, tx, h, fee); e != nil {
		return e
	}
	charged := decimal.Zero
	if h.HoldId.Valid {
		if bearer == SurplusPayer {
			charged = fee
			if h.Network == chainassets.TONTestnet {
				if !h.TonStorageNano.Valid || !h.TonSenderPaidNano.Valid || !h.TonFeeNano.Valid {
					return chainreceipt.ErrReceiveMismatch
				}
				charged, e = v.tonFee(h.TonFeeNano.Int64, h.TonStorageNano.Int64, h.TonSenderPaidNano.Int64)
				if e != nil {
					return e
				}
			}
			if h.Network == chainassets.BaseSepolia {
				charged, e = v.baseFee(h.ActualFeeWei.String)
				if e != nil {
					return e
				}
			}
		}
		if charged.IsPositive() {
			_, e = ledger.ConsumeWithReturn(ctx, tx, h.HoldId.Int64, []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: charged}}, fee.Sub(charged))
		} else {
			reason := am.HoldCancelled
			if state == ShortfallExpired {
				reason = am.HoldNotExecuted
			}
			_, e = ledger.Release(ctx, tx, h.HoldId.Int64, reason)
		}
		if e != nil {
			return e
		}
	}
	_, e = tx.ExecCtx(ctx, `UPDATE chain_receipt_shortfall SET state=?,fee_bearer=?,charged_usd=?,final_slot=NULLIF(?,0),second_event_id=?,actual_fee_wei=?,limit_usd=IF(?,0,limit_usd) WHERE id=?`, state, bearer, charged.StringFixed(2), slot, second, h.ActualFeeWei, state == ShortfallExpired || state == ShortfallFailed, h.Id)
	return e
}

func shortfallWire(h model.ChainReceiptShortfall, v Shortfall) ([]byte, error) {
	msg, e := v.Message()
	if e != nil || !verifySurplusSignature(v.Sponsor, string(msg), h.TxSignature.String) || !verifySurplusSignature(v.Wallet, string(msg), h.WalletSignature) {
		return nil, chainreceipt.ErrReceiveMismatch
	}
	sponsor, _ := base58.Decode(h.TxSignature.String)
	payer, _ := base58.Decode(h.WalletSignature)
	wire := append([]byte{2}, sponsor...)
	wire = append(wire, payer...)
	return append(wire, msg...), nil
}

// The only signing entrypoint is the isolated Devnet operator. Commit the
// signature before sending. An uncertain send is observation-only from then on.
func (s *ShortfallExecutor) Step(ctx context.Context, node SolShortfallNode, attempt string, key ed25519.PrivateKey, ceiling int64) (string, error) {
	var h model.ChainReceiptShortfall
	if e := s.conn.QueryRowCtx(ctx, &h, "SELECT * FROM chain_receipt_shortfall WHERE attempt_idx=? AND network=?", attempt, chainassets.SolanaDevnet); e != nil {
		return "", e
	}
	if h.State != ShortfallAuthorized && h.State != ShortfallSubmitted {
		return h.State, nil
	}
	v, e := acceptedShortfall(h)
	if e != nil {
		return h.State, e
	}
	t, e := v.transfer()
	if e != nil {
		return h.State, e
	}
	_, fee, usd, e := v.amounts()
	if e != nil {
		return h.State, e
	}
	if h.State == ShortfallAuthorized {
		expired := time.Now().Unix() >= v.ValidUntil
		msg, e := v.Message()
		if e != nil {
			return h.State, e
		}
		if !expired {
			if len(key) != ed25519.PrivateKeySize || base58.Encode(key.Public().(ed25519.PublicKey)) != v.Sponsor || fee > ceiling {
				return h.State, chainreceipt.ErrReceiveMismatch
			}
			if e = node.CheckSolShortfall(ctx, msg, t, v.Sponsor, fee); e != nil {
				return h.State, e
			}
		}
		var wire []byte
		next := ShortfallSubmitted
		e = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
			q, current, e := lockShortfall(ctx, tx, h.RequestId, attempt)
			if e != nil {
				return e
			}
			if current.State != ShortfallAuthorized || current.WalletSignature != h.WalletSignature || current.QuoteJson != h.QuoteJson || current.TxSignature.Valid {
				return chainreceipt.ErrReceiveConflict
			}
			// No platform signature exists. Expiry or a competing payment
			// invalidates this attempt and releases its fee immediately.
			if !expired && !q.MatchedEventId.Valid {
				e = validateShortfall(ctx, tx, q, current, v)
			}
			if expired || q.MatchedEventId.Valid || errors.Is(e, chainreceipt.ErrReceiveConflict) {
				next = ShortfallExpired
				return resolveShortfall(ctx, tx, s.ledger, current, v, next, "", 0, sql.NullInt64{})
			}
			if e != nil {
				return e
			}
			if e = checkShortfallHold(ctx, tx, current, usd); e != nil {
				return e
			}
			current.TxSignature = sql.NullString{String: base58.Encode(ed25519.Sign(key, msg)), Valid: true}
			if wire, e = shortfallWire(current, v); e != nil {
				return e
			}
			_, e = tx.ExecCtx(ctx, "UPDATE chain_receipt_shortfall SET state=?,tx_signature=? WHERE id=?", next, current.TxSignature, current.Id)
			return e
		})
		if e != nil {
			return h.State, e
		}
		if wire != nil {
			if e = node.SubmitSolDeposit(ctx, wire); e != nil {
				return next, errors.Join(chainsend.ErrOutcomeUnknown, e)
			}
		}
		return next, nil
	}
	wire, e := shortfallWire(h, v)
	if e != nil {
		return h.State, e
	}
	obs, e := node.ObserveSolShortfall(ctx, wire, t, fee)
	if e != nil {
		return h.State, e
	}
	if !obs.Finalized {
		return h.State, chainreceipt.ErrUnconfirmed
	}
	if obs.Fee != fee || obs.Slot <= 0 || obs.Funding != 0 {
		return h.State, chainreceipt.ErrReceiveMismatch
	}
	_, _, due := v.quantities()
	if !obs.Failed {
		_, e = chainreceipt.New(s.conn, s.tx, node).Record(ctx, chainreceipt.Request{Network: chainassets.SolanaDevnet, AssetID: t.AssetID, Signature: h.TxSignature.String, Recipient: v.Collector, Atoms: due})
		if e != nil {
			return h.State, e
		}
	}
	return s.finishShortfall(ctx, h, v, obs.Failed, obs.Slot, sql.NullString{}, func(tx sqlx.Session, q *model.ChainReceiveRequest, p chainreceipt.SupplementPart) (int64, bool, error) {
		return chainreceipt.SolShortfallDelivery(ctx, tx, q, p, h.TxSignature.String, v.Sponsor, obs.Slot, obs.Fee)
	})
}

type shortfallDelivery func(sqlx.Session, *model.ChainReceiveRequest, chainreceipt.SupplementPart) (int64, bool, error)

func (s *ShortfallExecutor) finishShortfall(ctx context.Context, h model.ChainReceiptShortfall, v Shortfall, failed bool, slot int64, wei sql.NullString, delivery shortfallDelivery) (string, error) {
	attempt := h.AttemptIdx
	_, first, _ := v.quantities()
	next := ShortfallFeeReview
	e := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		q, current, e := lockShortfall(ctx, tx, h.RequestId, attempt)
		if e != nil {
			return e
		}
		if current.Network != h.Network || current.TonAuthHash != h.TonAuthHash || current.TonOrderSignature != h.TonOrderSignature || current.TonPlatformSignature != h.TonPlatformSignature || current.BaseWire != h.BaseWire || q.AssetId != shortfallAsset(v.AssetID) || current.TxSignature != h.TxSignature || current.QuoteJson != h.QuoteJson || current.WalletSignature != h.WalletSignature {
			return chainreceipt.ErrReceiveConflict
		}
		if current.State != ShortfallSubmitted {
			next = current.State
			return nil
		}
		current.ActualFeeWei = wei
		receiptHash := h.TxSignature.String
		var publicKey string
		if h.Network == chainassets.TONTestnet {
			current.TonFeeNano, current.TonStorageNano, current.TonSenderPaidNano = h.TonFeeNano, h.TonStorageNano, h.TonSenderPaidNano
			if _, e = tx.ExecCtx(ctx, `UPDATE chain_receipt_shortfall SET ton_fee_nano=?,ton_storage_nano=?,ton_sender_paid_nano=?,ton_receive_hash=? WHERE id=?`, h.TonFeeNano, h.TonStorageNano, h.TonSenderPaidNano, h.TonReceiveHash, h.Id); e != nil {
				return e
			}
			receiptHash = h.TonReceiveHash.String
			publicKey = v.TON.Terms.UserKey
		}
		if failed {
			if h.Network == chainassets.TONTestnet && h.FeeBearer == SurplusPlatform {
				next = ShortfallFailed
				return resolveShortfall(ctx, tx, s.ledger, current, v, next, SurplusPlatform, slot, sql.NullInt64{})
			}
			_, e = tx.ExecCtx(ctx, "UPDATE chain_receipt_shortfall SET state=?,final_slot=?,actual_fee_wei=?,limit_usd=0 WHERE id=?", next, slot, wei, h.Id)
			return e
		}
		next = ShortfallUnapplied
		var second sql.NullInt64
		if !q.MatchedEventId.Valid {
			p, e := chainreceipt.LockShortfall(ctx, tx, q, h.FirstEventId)
			if e != nil {
				return e
			}
			if p.Signature != v.FirstSignature || p.AmountAtoms != first || p.InstructionIndex != v.FirstInstruction || p.RecipientOwner != v.Collector || p.SourceOwner != v.Wallet {
				return chainreceipt.ErrReceiveMismatch
			}
			id, onTime, e := delivery(tx, q, p)
			if e != nil {
				return e
			}
			second = sql.NullInt64{Int64: id, Valid: true}
			if onTime {
				e = chainreceipt.CheckShortfallGap(ctx, tx, q, p, receiptHash)
				if e != nil && !errors.Is(e, chainreceipt.ErrReceiveConflict) {
					return e
				}
				if e == nil {
					revision, e := receiptRevision(ctx, tx, id, receiptHash)
					if e != nil {
						return e
					}
					_, e = tx.ExecCtx(ctx, `INSERT INTO chain_receipt_supplement(request_id,first_event_id,second_event_id,first_revision,second_revision,proposal_idx,user_id,wallet_signature,signed_until,confirmed_at,network,wallet_public_key) VALUES (?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(6),?,?)`, q.Id, p.Id, id, h.FirstRevision, revision, attempt, h.UserId, h.WalletSignature, v.ValidUntil, h.Network, publicKey)
					if e != nil {
						return e
					}
					if _, e = tx.ExecCtx(ctx, "UPDATE chain_receive_request SET matched_event_id=? WHERE id=? AND matched_event_id IS NULL", p.Id, q.Id); e != nil {
						return e
					}
					next = chainreceipt.ShortfallApplied
				}
			}
		}
		return resolveShortfall(ctx, tx, s.ledger, current, v, next, h.Responsibility, slot, second)
	})
	if e != nil {
		return h.State, e
	}
	return next, nil
}
