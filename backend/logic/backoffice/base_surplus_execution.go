package backoffice

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type BaseSurplusReturns struct {
	conn sqlx.SqlConn
	tx   *transaction.Runner
}

func (s *Service) BaseSurplusReturns() *BaseSurplusReturns {
	return &BaseSurplusReturns{s.store.conn, s.tx}
}
func NewSepoliaSurplusReturns(db *sql.DB) *BaseSurplusReturns {
	return &BaseSurplusReturns{sqlx.NewSqlConnFromDB(db), transaction.New(db)}
}

func (s *BaseSurplusReturns) sender(chain *chainassets.Service, sender string) (*chainsend.Base, error) {
	send, err := chainsend.NewBase(s.conn, sender, chain, chainreceipt.NewBase(s.conn, s.tx, chain))
	if err != nil {
		return nil, err
	}
	return send.WithSurplus(s), nil
}

func baseSurplusKey(a model.ChainBaseSurplusAttempt) string {
	return fmt.Sprintf("%s%d:%d", chainsend.BaseSurplusPrefix, a.EventId, a.PreviousId)
}

// Inspect resolves an operator's public incoming hash to the accepted quote.
// The application never accepts an operator-supplied refund amount or wallet.
func (s *BaseSurplusReturns) Inspect(ctx context.Context, hash string, logIndex int) (BaseSurplus, error) {
	kind := chainreceipt.EVMLog
	if logIndex == -1 {
		kind, logIndex = chainreceipt.EVMValue, 0
	}
	var event int64
	err := s.conn.QueryRowCtx(ctx, &event, `SELECT e.id FROM chain_transfer_event e JOIN chain_observed_transaction x ON x.id=e.transaction_id
 WHERE x.network=? AND x.signature=? AND e.event_kind=? AND e.instruction_index=?`, chainassets.BaseSepolia, hash, kind, logIndex)
	if err != nil {
		return BaseSurplus{}, err
	}
	v, err := readBaseSurplus(ctx, s.conn, event, false)
	if err != nil {
		return v, err
	}
	if err = v.showConsent(); err != nil {
		return v, err
	}
	if v.Previous != 0 && v.QuoteIdx == "" {
		err = s.conn.QueryRowCtx(ctx, &v.QuoteIdx, "SELECT quote_idx FROM chain_base_surplus_attempt WHERE payout_id=?", v.Previous)
	}
	return v, err
}

func (s *BaseSurplusReturns) Find(ctx context.Context, idx string) (BaseSurplus, error) {
	var id int64
	if len(idx) != 32 {
		return BaseSurplus{}, chainsend.ErrInvalidRequest
	}
	if e := s.conn.QueryRowCtx(ctx, &id, "SELECT event_id FROM chain_base_surplus_attempt WHERE quote_idx=?", idx); e != nil {
		return BaseSurplus{}, e
	}
	return readBaseSurplus(ctx, s.conn, id, false)
}

func acceptedBaseSurplus(ctx context.Context, tx sqlx.Session, v *BaseSurplus, idx string, lock bool) (model.ChainBaseSurplusAttempt, error) {
	a, e := baseSurplusAttempt(ctx, tx, *v, lock)
	if e != nil {
		return a, e
	}
	if v.State != SurplusReady || idx != a.QuoteIdx || a.PayoutId.Valid || a.ValidUntil <= time.Now().Unix() || v.applyAttempt(a) != nil || !verifyBaseSurplus(v.Wallet, v.Message(), a.WalletSignature) {
		return a, chainsend.ErrConflict
	}
	return a, nil
}

// Sign only the exact approved quote. No key is passed through an API or a worker.
func (s *BaseSurplusReturns) Sign(ctx context.Context, chain *chainassets.Service, idx string, key *ecdsa.PrivateKey, limit *big.Int) (BaseSurplus, error) {
	v, e := s.Find(ctx, idx)
	if e != nil {
		return v, e
	}
	if v.State != SurplusReady {
		var signed bool
		e = s.conn.QueryRowCtx(ctx, &signed, "SELECT EXISTS(SELECT 1 FROM chain_base_surplus_attempt WHERE quote_idx=? AND payout_id=?)", idx, v.Previous)
		if e == nil && !signed {
			e = chainsend.ErrConflict
		}
		return v, e
	}
	a, e := acceptedBaseSurplus(ctx, s.conn, &v, idx, false)
	if e != nil {
		return v, e
	}
	budget, _ := baseSurplusAmount(v.BudgetWei)
	if limit == nil || budget.Cmp(limit) > 0 {
		return v, chainsend.ErrInvalidRequest
	}
	net, _ := baseSurplusAmount(v.NetAtoms)
	env, until, e := chain.BaseSurplusEnvelope(ctx, v.Asset, v.Sponsor, v.Wallet, net, budget)
	if e != nil {
		return v, e
	}
	send, e := s.sender(chain, v.Sponsor)
	if e != nil {
		return v, e
	}
	transfer := chainsend.BaseTransfer{AssetID: v.Asset, Recipient: v.Wallet, WeiAmount: v.NetAtoms}
	if v.Asset == baseusdc.AssetID {
		transfer.WeiAmount, transfer.TokenAtoms = "0", v.NetAtoms
	}
	intent := chainsend.BaseWithdrawalSigning{BaseTransfer: transfer, Sender: v.Sponsor, Nonce: env.Nonce, GasLimit: env.Gas, MaxFeePerGas: decimal.NewFromBigInt(env.GasFeeCap, 0), PriorityFeePerGas: decimal.NewFromBigInt(env.GasTipCap, 0), ExpiresAt: until}
	e = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		current, err := readBaseSurplus(ctx, tx, v.Event, true)
		if err != nil {
			return err
		}
		if current.Previous == v.Previous && current.State == SurplusReady {
			locked, err := acceptedBaseSurplus(ctx, tx, &current, idx, true)
			if err != nil {
				return err
			}
			if locked != a || current != v {
				return chainsend.ErrConflict
			}
			id, _, err := send.InsertSurplus(ctx, tx, baseSurplusKey(a), intent, key)
			if err != nil {
				return err
			}
			if _, err = tx.ExecCtx(ctx, "UPDATE chain_base_surplus_attempt SET payout_id=? WHERE id=?", id, a.Id); err != nil {
				return err
			}
			_, err = tx.ExecCtx(ctx, "UPDATE chain_base_surplus_return SET state=?,payout_id=? WHERE event_id=?", SurplusPaying, id, v.Event)
			return err
		}
		return chainsend.ErrConflict
	})
	if e != nil {
		return v, e
	}
	return s.Find(ctx, idx)
}

func (s *BaseSurplusReturns) Step(ctx context.Context, chain *chainassets.Service, idx, hash string) (BaseSurplus, error) {
	v, e := s.Find(ctx, idx)
	if e != nil {
		return v, e
	}
	if hash == "" || hash != v.Outgoing {
		return v, chainsend.ErrConflict
	}
	var a model.ChainBaseSurplusAttempt
	if e = s.conn.QueryRowCtx(ctx, &a, "SELECT * FROM chain_base_surplus_attempt WHERE payout_id=? AND quote_idx=?", v.Previous, idx); e != nil {
		return v, e
	}
	if v.State != SurplusPaying {
		return v, nil
	}
	send, e := s.sender(chain, a.Sponsor)
	if e != nil {
		return v, e
	}
	if _, e = send.Step(ctx, baseSurplusKey(a)); e != nil {
		return v, e
	}
	return s.Find(ctx, idx)
}

func basePayoutAtoms(p *pm.BasePayout) string {
	if p.AssetId == baseusdc.AssetID {
		return p.TokenAtoms
	}
	return p.WeiAmount
}

// The same original wallet signature must authorize both the first submission
// and every recovery. Expiry constrains signing, not observation of an existing hash.
func boundBaseSurplus(ctx context.Context, tx sqlx.Session, p *pm.BasePayout, lock bool) (v BaseSurplus, a model.ChainBaseSurplusAttempt, err error) {
	err = tx.QueryRowCtx(ctx, &a, "SELECT * FROM chain_base_surplus_attempt WHERE payout_id=?", p.Id)
	if err != nil {
		return
	}
	v, err = readBaseSurplus(ctx, tx, a.EventId, lock)
	if err != nil {
		return
	}
	if v.Previous != p.Id || v.Outgoing != p.TxHash || p.RequestKey != baseSurplusKey(a) || p.Sender != a.Sponsor || p.Recipient != v.Wallet || p.AssetId != v.Asset {
		return v, a, chainsend.ErrConflict
	}
	if v.State != SurplusPaying {
		return
	}
	original := v
	original.Previous, original.Outgoing = a.PreviousId, ""
	if a.PreviousId != 0 {
		err = tx.QueryRowCtx(ctx, &original.Outgoing, `SELECT p.tx_hash FROM base_payout p JOIN chain_base_surplus_attempt b ON b.payout_id=p.id
 WHERE p.id=? AND b.event_id=? AND p.state=? AND b.fee_bearer<>''`, a.PreviousId, v.Event, chainsend.BaseFailed)
		if err != nil {
			return
		}
	}
	if a.ActualWei.Valid || original.applyAttempt(a) != nil || original.NetAtoms != basePayoutAtoms(p) || !verifyBaseSurplus(original.Wallet, original.Message(), a.WalletSignature) {
		return v, a, chainsend.ErrConflict
	}
	return
}

func (s *BaseSurplusReturns) ValidateBasePayout(ctx context.Context, p *pm.BasePayout) (string, error) {
	v, a, e := boundBaseSurplus(ctx, s.conn, p, false)
	if e != nil {
		return "", e
	}
	if v.State != SurplusPaying {
		return "", chainsend.ErrConflict
	}
	return a.BudgetWei, nil
}

func (s *BaseSurplusReturns) SettleBasePayout(ctx context.Context, p *pm.BasePayout, stored chainreceipt.Stored, failure *chainreceipt.BasePayoutFailure) error {
	facts := stored.Receipt.Transaction
	if failure != nil {
		facts = failure.Transaction()
	}
	if facts.Network != chainassets.BaseSepolia || facts.Signature != p.TxHash || facts.FeePayer != p.Sender {
		return chainsend.ErrConflict
	}
	if _, e := baseSurplusAmount(facts.FeeAtoms); e != nil {
		return e
	}
	return s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		v, a, e := boundBaseSurplus(ctx, tx, p, true)
		if e != nil {
			return e
		}
		if v.State != SurplusPaying {
			if a.ActualWei.String == facts.FeeAtoms && a.FailureJson.Valid == (failure != nil) {
				return nil
			}
			return chainsend.ErrConflict
		}
		status, recovery, bearer, state := chainsend.BaseFailed, chainsend.RecoveryFailed, "", SurplusFeeReview
		pending, charged := v.PendingAtoms, v.ChargedAtoms
		var proof, logIndex any
		if failure != nil {
			proof = failure.EvidenceJSON()
		} else {
			logIndex, e = verifiedBaseDelivery(ctx, tx, p, facts, stored.Receipt.Event.Instruction)
			if e != nil {
				return e
			}
			status, recovery, bearer, state = chainsend.BaseConfirmed, chainsend.RecoveryConfirmed, v.Responsibility, SurplusReturned
			pending, charged, e = baseSurplusBalance(v.Asset, a, bearer, facts.FeeAtoms, basePayoutAtoms(p))
			if e != nil {
				return e
			}
			if pending != "0" {
				state = SurplusResidual
			}
		}
		if e = finishBasePayout(ctx, tx, p, status, recovery, logIndex); e != nil {
			return e
		}
		if _, e = tx.ExecCtx(ctx, "UPDATE chain_base_surplus_attempt SET actual_wei=?,failure_json=?,fee_bearer=? WHERE id=?", facts.FeeAtoms, proof, bearer, a.Id); e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE chain_base_surplus_return SET state=?,pending_atoms=?,charged_atoms=? WHERE event_id=?", state, pending, charged, v.Event)
		return e
	})
}

// Check the persisted original event, including the USDC contract and log
// position. A node acknowledgement alone is not evidence of delivery.
func verifiedBaseDelivery(ctx context.Context, tx sqlx.Session, p *pm.BasePayout, facts chainreceipt.Transaction, ix int) (any, error) {
	kind, contract := chainreceipt.EVMValue, ""
	var logIndex any
	if p.AssetId == baseusdc.AssetID {
		kind, contract = chainreceipt.EVMLog, strings.ToLower(baseusdc.SepoliaContract)
		logIndex = ix
	} else if ix != 0 {
		return nil, chainsend.ErrConflict
	}
	var delivered bool
	e := tx.QueryRowCtx(ctx, &delivered, `SELECT EXISTS(SELECT 1 FROM chain_observed_transaction x JOIN chain_transfer_event e ON e.transaction_id=x.id
 WHERE x.network=? AND x.signature=? AND x.fee_payer=? AND x.fee_atoms=? AND e.event_kind=? AND e.instruction_index=? AND LOWER(e.mint)=? AND e.asset_id=? AND e.source_owner=? AND e.recipient_owner=? AND e.amount_atoms=?)`, facts.Network, p.TxHash, p.Sender, facts.FeeAtoms, kind, ix, contract, p.AssetId, p.Sender, p.Recipient, basePayoutAtoms(p))
	if e != nil {
		return nil, e
	}
	if !delivered {
		return nil, chainsend.ErrConflict
	}
	return logIndex, nil
}

func finishBasePayout(ctx context.Context, tx sqlx.Session, p *pm.BasePayout, status, recovery string, logIndex any) error {
	res, e := tx.ExecCtx(ctx, `UPDATE base_payout SET state=?,transfer_log_index=?,recovery_state=?,recovery_lease_until=NULL,recovery_checked_at=UTC_TIMESTAMP(6),recovery_error='',updated_at=UTC_TIMESTAMP(6)
 WHERE id=? AND tx_hash=? AND state IN (?,?)`, status, logIndex, recovery, p.Id, p.TxHash, chainsend.Signed, chainsend.Submitted)
	if e != nil {
		return e
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return chainsend.ErrConflict
	}
	return nil
}
