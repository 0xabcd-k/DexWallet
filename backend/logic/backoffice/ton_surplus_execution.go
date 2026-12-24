package backoffice

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"errors"
	"strconv"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type TONSurplusReturns struct {
	conn sqlx.SqlConn
	tx   *transaction.Runner
}

func (s *Service) TONSurplusReturns() *TONSurplusReturns {
	return &TONSurplusReturns{s.store.conn, s.tx}
}
func NewTestnetTONSurplusReturns(db *sql.DB) *TONSurplusReturns {
	return &TONSurplusReturns{sqlx.NewSqlConnFromDB(db), transaction.New(db)}
}

type TONSurplusNode interface {
	tonSurplusUSDTNode
	chainsend.Broadcaster
	chainreceipt.TONSource
	CheckTONSettlement(context.Context, chainassets.TONWithdrawalConfig, string, string, int64) (chainassets.TONWithdrawalPreview, error)
}

func (s *TONSurplusReturns) Inspect(ctx context.Context, incoming string) (TONSurplus, error) {
	var id int64
	err := s.conn.QueryRowCtx(ctx, &id, `SELECT e.id FROM chain_transfer_event e JOIN chain_observed_transaction x ON x.id=e.transaction_id
 WHERE x.network=? AND x.signature=? AND e.event_kind IN (?,?) AND e.instruction_index=0`, chainassets.TONTestnet, incoming, chainreceipt.TONIncoming, chainreceipt.TONJetton)
	if err != nil {
		return TONSurplus{}, err
	}
	v, err := readTONSurplus(ctx, s.conn, id, false)
	if err != nil {
		return v, err
	}
	if err = v.showConsent(); err != nil {
		return v, err
	}
	if v.Previous != 0 && v.QuoteIdx == "" {
		err = s.conn.QueryRowCtx(ctx, &v.QuoteIdx, "SELECT quote_idx FROM chain_ton_surplus_attempt WHERE intent_id=?", v.Previous)
	}
	return v, err
}

func (s *TONSurplusReturns) executor(node TONSurplusNode, w chainsend.Wallet) (*chainsend.TON, error) {
	exec, err := chainsend.NewTON(chainsend.NewStore(s.conn, s.tx), w, nil, node)
	if err != nil {
		return nil, err
	}
	exec.WithTONSurplus(s)
	return exec, nil
}

// Recheck exactly the signed message value. Recipient storage may have changed
// since the preview. Only a positive gain is admissible.
func (s *TONSurplusReturns) Sign(ctx context.Context, node TONSurplusNode, incoming, quote string, key ed25519.PrivateKey, limit int64, tonAPI string) (TONSurplus, error) {
	v, err := s.Inspect(ctx, incoming)
	if err != nil {
		return v, err
	}
	if quote == "" || v.QuoteIdx != quote || limit <= 0 || len(key) != ed25519.PrivateKeySize {
		return v, chainsend.ErrInvalidRequest
	}
	if v.State != SurplusAuthorized {
		if v.Previous != 0 {
			return v, nil
		}
		return v, chainsend.ErrConflict
	}
	if v.Budget > limit {
		return v, chainassets.ErrTONWithdrawalFeeBudget
	}
	cfg := chainassets.TONWithdrawalConfig{Treasury: v.Sponsor, TonAPIURL: tonAPI}
	wallet := chainsend.Wallet{PublicKey: key.Public().(ed25519.PublicKey)}
	var native chainassets.TONWithdrawalPreview
	var token chainassets.TONUSDTWithdrawalPreview
	expiry := time.Unix(v.ValidUntil, 0)
	if v.Asset == chainassets.TONDepositTestUSDT {
		cfg.JettonFeeBudgetNano = v.Budget
		token, err = node.CheckTONUSDTSettlement(ctx, cfg, v.Wallet, v.PublicKey, v.Send)
		if err != nil {
			return v, err
		}
		if !v.matchesUSDT(token) {
			return v, chainsend.ErrConflict
		}
		if expiry.Before(token.ExpiresAt) {
			token.ExpiresAt = expiry
		}
		wallet.SubwalletID, wallet.JettonMaster = token.Subwallet, chainassets.TONDepositTestMaster
	} else {
		cfg.FeeBudgetNano = v.Budget
		native, err = node.CheckTONSettlement(ctx, cfg, v.Wallet, v.PublicKey, v.Send)
		if err != nil {
			return v, err
		}
		if !v.matches(native) {
			return v, chainsend.ErrConflict
		}
		if expiry.Before(native.ExpiresAt) {
			native.ExpiresAt = expiry
		}
		wallet.SubwalletID = native.Subwallet
	}
	exec, err := s.executor(node, wallet)
	if err != nil {
		return v, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		current, e := readTONSurplus(ctx, tx, v.Event, true)
		if e != nil {
			return e
		}
		if current.showConsent() != nil || current != v {
			return chainsend.ErrConflict
		}
		a, e := tonSurplusAttempt(ctx, tx, current, true)
		if e != nil {
			return e
		}
		if a.IntentId.Valid || current.apply(a) != nil || current != v || !verifyTONSurplus(v.Wallet, a.PublicKey, v.Message(), a.WalletSignature) {
			return chainsend.ErrInvalidSignature
		}
		var id int64
		if v.Asset == chainassets.TONDepositTestUSDT {
			id, _, e = exec.InsertTONUSDTSurplus(ctx, tx, chainsend.TONSurplusPrefix+quote, token, key)
		} else {
			id, _, e = exec.InsertTONSurplus(ctx, tx, chainsend.TONSurplusPrefix+quote, native, key)
		}
		if e != nil {
			return e
		}
		if _, e = tx.ExecCtx(ctx, "UPDATE chain_ton_surplus_attempt SET intent_id=? WHERE id=?", id, a.Id); e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE chain_ton_surplus_return SET state=?,intent_id=? WHERE event_id=?", SurplusPaying, id, v.Event)
		return e
	})
	if err != nil {
		return v, err
	}
	return s.Inspect(ctx, incoming)
}

func (s *TONSurplusReturns) Step(ctx context.Context, node TONSurplusNode, incoming, quote, hash string, checkOnly bool) (TONSurplus, error) {
	v, err := s.Inspect(ctx, incoming)
	if err != nil {
		return v, err
	}
	if quote == "" || hash == "" || v.QuoteIdx != quote || v.Outgoing != hash {
		return v, chainsend.ErrConflict
	}
	if v.State != SurplusPaying {
		return v, nil
	}
	p, err := pm.NewChainSendIntentModel(s.conn).FindOne(ctx, v.Previous)
	if err != nil {
		return v, err
	}
	if p.RequestKey != chainsend.TONSurplusPrefix+quote || p.BodyHash != hash {
		return v, chainsend.ErrConflict
	}
	pub, err := hex.DecodeString(p.PublicKey)
	if err != nil {
		return v, err
	}
	wallet := chainsend.Wallet{PublicKey: pub, SubwalletID: uint32(p.SubwalletId)}
	if v.Asset == chainassets.TONDepositTestUSDT {
		wallet.JettonMaster = chainassets.TONDepositTestMaster
	}
	exec, err := s.executor(node, wallet)
	if err != nil {
		return v, err
	}
	receipts := chainreceipt.NewTON(s.conn, s.tx, node)
	if checkOnly {
		_, err = exec.Reconcile(ctx, p.RequestKey, receipts)
	} else {
		_, err = exec.Step(ctx, p.RequestKey, receipts)
	}
	if err != nil && !errors.Is(err, chainsend.ErrTONWithdrawalFailed) {
		return v, err
	}
	return s.Inspect(ctx, incoming)
}

// Reconstruct the consent before broadcast and settlement, even if its time
// window for signing a new message has since closed.
func boundTONSurplus(ctx context.Context, tx sqlx.Session, p *pm.ChainSendIntent, lock bool) (v TONSurplus, a model.ChainTonSurplusAttempt, err error) {
	var event int64
	if err = tx.QueryRowCtx(ctx, &event, "SELECT event_id FROM chain_ton_surplus_attempt WHERE intent_id=?", p.Id); err != nil {
		return
	}
	if v, err = readTONSurplus(ctx, tx, event, lock); err != nil {
		return
	}
	if p.Network != chainassets.TONTestnet || p.AssetId != v.Asset || v.Previous != p.Id || v.Outgoing != p.BodyHash || p.Recipient != v.Wallet {
		return v, a, chainsend.ErrConflict
	}
	query := "SELECT * FROM chain_ton_surplus_attempt WHERE intent_id=?"
	if lock {
		query += " FOR UPDATE"
	}
	if err = tx.QueryRowCtx(ctx, &a, query, p.Id); err != nil {
		return
	}
	if a.EventId != v.Event || a.Sponsor != p.Sender || p.RequestKey != chainsend.TONSurplusPrefix+a.QuoteIdx {
		return v, a, chainsend.ErrConflict
	}
	if a.ActualNano.Valid {
		if v.State == SurplusPaying {
			return v, a, chainsend.ErrConflict
		}
		return v, a, nil
	}
	if v.State != SurplusPaying {
		return v, a, chainsend.ErrConflict
	}
	original := v
	original.Previous, original.Outgoing = a.PreviousId, ""
	if original.Previous != 0 {
		if err = tx.QueryRowCtx(ctx, &original.Outgoing, "SELECT body_hash FROM chain_send_intent WHERE id=?", original.Previous); err != nil {
			return
		}
	}
	if original.apply(a) != nil || strconv.FormatInt(original.Send, 10) != p.AmountAtoms || !verifyTONSurplus(original.Wallet, a.PublicKey, original.Message(), a.WalletSignature) {
		return v, a, chainsend.ErrConflict
	}
	return
}
func (s *TONSurplusReturns) ValidateTONSurplus(ctx context.Context, p *pm.ChainSendIntent) error {
	_, a, err := boundTONSurplus(ctx, s.conn, p, false)
	if err == nil && a.ActualNano.Valid && p.RecoveryState != chainsend.RecoveryConfirmed {
		return chainsend.ErrConflict
	}
	return err
}

func (s *TONSurplusReturns) SettleTONSurplus(ctx context.Context, p *pm.ChainSendIntent, c chainreceipt.TONNativeWithdrawalCost) error {
	cost, err := nativeTONCost(p, c)
	if err != nil {
		return err
	}
	return s.record(ctx, p, cost)
}

func (s *TONSurplusReturns) SettleTONUSDTSurplus(ctx context.Context, p *pm.ChainSendIntent, c chainreceipt.TONJettonWithdrawalCost) error {
	cost, err := jettonTONCost(p, c)
	if err != nil {
		return err
	}
	cost.gain, err = strconv.ParseInt(p.AmountAtoms, 10, 64)
	if err != nil {
		return err
	}
	return s.record(ctx, p, cost)
}

func (s *TONSurplusReturns) FailTONSurplus(ctx context.Context, p *pm.ChainSendIntent, f *chainreceipt.TONWithdrawalFailure) error {
	cost, err := failedTONCost(p, f)
	if err != nil {
		return err
	}
	return s.record(ctx, p, cost)
}
func (s *TONSurplusReturns) record(ctx context.Context, p *pm.ChainSendIntent, c tonSettlementCost) error {
	if c.receipt == "" || c.fee < 0 || c.storage < 0 {
		return chainsend.ErrConflict
	}
	return s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		v, a, err := boundTONSurplus(ctx, tx, p, true)
		if err != nil {
			return err
		}
		if a.ActualNano.Valid {
			if a.ActualNano.Int64 == c.fee && a.StorageNano == c.storage && a.GainAtoms == c.gain && a.FundingNano == c.funding && a.FailureJson.Valid == (c.failure != nil) {
				return nil
			}
			return chainsend.ErrConflict
		}
		state, recovery, bearer := SurplusFeeReview, chainsend.RecoveryFailed, ""
		pending, charged := a.GrossAtoms, a.PriorAtoms
		var failure any
		shortfall := false
		if c.failure != nil {
			failure, shortfall = c.failure.EvidenceJSON(), c.failure.Facts().PlatformShortfall
		} else {
			sent, e := strconv.ParseInt(p.AmountAtoms, 10, 64)
			if e != nil {
				return e
			}
			pending, charged, e = tonSurplusBalance(v.Asset, a, v.Responsibility, c.fee, c.funding, sent)
			if e != nil {
				return e
			}
			state, recovery, bearer = SurplusReturned, chainsend.RecoveryConfirmed, v.Responsibility
			if pending > 0 {
				state = SurplusResidual
			}
		}
		if err = finishTONIntent(ctx, tx, p, recovery, c.receipt); err != nil {
			return err
		}
		if _, err = tx.ExecCtx(ctx, "UPDATE chain_ton_surplus_attempt SET actual_nano=?,storage_nano=?,gain_atoms=?,funding_nano=?,jetton_evidence=NULLIF(?,''),failure_json=?,platform_shortfall=?,fee_bearer=? WHERE id=?", c.fee, c.storage, c.gain, c.funding, c.jettonEvidence, failure, shortfall, bearer, a.Id); err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE chain_ton_surplus_return SET state=?,pending_atoms=?,charged_atoms=? WHERE event_id=?", state, pending, charged, v.Event)
		return err
	})
}
