package backoffice

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type TONSurplusAccess struct {
	Wallet, PublicKey, Signature string
	Until                        int64
}

func (a TONSurplusAccess) Message(userIdx string) string {
	return fmt.Sprintf(`DexWallet TON surplus inquiry v1
Network: ton-testnet (-3)
Account: %s
Wallet: %s
Read refunds and request quotes only. No payment or fee authorization.
Valid until (Unix): %d`, userIdx, a.Wallet, a.Until)
}

func verifyTONSurplus(owner, publicKey, message, signature string) bool {
	if len(publicKey) != ed25519.PublicKeySize*2 || len(signature) != ed25519.SignatureSize*2 {
		return false
	}
	pub, e1 := hex.DecodeString(publicKey)
	sig, e2 := hex.DecodeString(signature)
	return e1 == nil && e2 == nil && chainassets.TONTestnetWalletMatches(owner, pub) && ed25519.Verify(pub, []byte(message), sig)
}

type TONSurplus struct {
	EventIdx       string        `db:"-"`
	Event          int64         `db:"event_id" json:"-"`
	Previous       int64         `db:"previous_id" json:"-"`
	Incoming       string        `db:"signature"`
	Wallet         string        `db:"source_owner"`
	Collector      string        `db:"recipient_owner"`
	Excess         string        `db:"excess_atoms"`
	Pending        string        `db:"pending"`
	Charged        int64         `db:"charged"`
	State          string        `db:"return_state"`
	Responsibility string        `db:"fault"`
	Outgoing       string        `db:"outgoing"`
	Sent           string        `db:"sent"`
	Gain           int64         `db:"gain"`
	LastFee        sql.NullInt64 `db:"last_fee"`
	QuoteIdx       string        `db:"quote_idx"`
	Sponsor        string        `db:"sponsor"`
	PublicKey      string        `db:"public_key"`
	Budget         int64         `db:"budget"`
	EstimatedGain  int64         `db:"estimated_gain"`
	ValidUntil     int64         `db:"valid_until"`
	Send, TotalCap int64         `db:"-"`
}

func (v TONSurplus) Message() string {
	return fmt.Sprintf(`DexWallet TON surplus refund v1
Network: ton-testnet (-3)
Quote: %s
Incoming: %s
Collector: %s
Refund wallet: %s
Sponsor: %s
Previous refund: %s
Responsibility: %s
All amounts in nanoton
Original excess: %s
Pending: %s
Already charged: %d
Sending fee budget: %d
Cumulative payer cap including failed attempts: %d
Fixed send: %d
Estimated wallet gain after recipient fees: %d
Unused budget remains owed. No automatic second transfer.
Valid until (Unix): %d`, v.QuoteIdx, v.Incoming, v.Collector, v.Wallet, v.Sponsor, v.Outgoing, v.Responsibility,
		v.Excess, v.Pending, v.Charged, v.Budget, v.TotalCap, v.Send, v.EstimatedGain, v.ValidUntil)
}

// The wallet receives the fixed message value. Its own fees reduce the gain
// and must never also be deducted from the remaining liability.
func (v *TONSurplus) terms() error {
	gross, e := strconv.ParseInt(v.Pending, 10, 64)
	original, err := strconv.ParseInt(v.Excess, 10, 64)
	if e != nil || err != nil || gross <= 0 || original < gross || original-gross != v.Charged || v.Budget <= 0 || v.Wallet == v.Sponsor {
		return chainsend.ErrConflict
	}
	v.Send, v.TotalCap = gross, v.Charged
	switch v.Responsibility {
	case SurplusPayer:
		if gross <= v.Budget {
			return apperror.New(apperror.InsufficientBalance, nil)
		}
		v.Send -= v.Budget
		v.TotalCap += v.Budget
	case SurplusPlatform:
		if v.Charged != 0 {
			return chainsend.ErrConflict
		}
	default:
		return chainsend.ErrConflict
	}
	return nil
}

func (v *TONSurplus) apply(a model.ChainTonSurplusAttempt) error {
	if a.EventId != v.Event || a.PreviousId != v.Previous || strconv.FormatInt(a.GrossNano, 10) != v.Pending || a.PriorNano != v.Charged {
		return chainsend.ErrConflict
	}
	v.QuoteIdx, v.Sponsor, v.PublicKey, v.ValidUntil = a.QuoteIdx, a.Sponsor, a.PublicKey, a.ValidUntil
	v.Budget, v.EstimatedGain = a.BudgetNano, a.EstimatedGainNano
	if err := v.terms(); err != nil {
		return err
	}
	if v.EstimatedGain <= 0 || v.EstimatedGain > v.Send {
		return chainsend.ErrConflict
	}
	return nil
}

func (v *TONSurplus) showConsent() error {
	if v.State != SurplusReady || v.ValidUntil <= time.Now().Unix() {
		v.QuoteIdx, v.Sponsor, v.PublicKey = "", "", ""
		v.Budget, v.EstimatedGain, v.ValidUntil = 0, 0, 0
		return nil
	}
	v.State = SurplusAuthorized
	return v.terms()
}

func reviewTONSurplus(ctx context.Context, tx sqlx.Session, src surplusSource, hash, fault string) (string, string, error) {
	var r model.ChainTonSurplusReturn
	err := tx.QueryRowCtx(ctx, &r, "SELECT * FROM chain_ton_surplus_return WHERE event_id=? FOR UPDATE", src.Event)
	before := fmt.Sprintf("%s excess %s nanoton", src.Signature, src.Excess)
	if hash == "" {
		if err == nil {
			if r.Responsibility == fault {
				return "", "", nil
			}
			return "", "", chainreceipt.ErrReceiveConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", "", err
		}
		amount, e := strconv.ParseInt(src.Excess, 10, 64)
		if e != nil || amount <= 0 {
			return "", "", chainreceipt.ErrReceiveMismatch
		}
		var internal bool
		if e = tx.QueryRowCtx(ctx, &internal, "SELECT EXISTS(SELECT 1 FROM chain_receive_address WHERE network=? AND owner=?)", src.Network, src.Wallet); e != nil {
			return "", "", e
		}
		if internal {
			return "", "", chainreceipt.ErrReceiveMismatch
		}
		_, e = tx.ExecCtx(ctx, "INSERT INTO chain_ton_surplus_return(event_id,responsibility,state,pending_nano) VALUES(?,?,?,?)", src.Event, fault, SurplusReady, amount)
		return before, fault, e
	}
	if err != nil {
		return "", "", err
	}
	var a model.ChainTonSurplusAttempt
	err = tx.QueryRowCtx(ctx, &a, `SELECT a.* FROM chain_ton_surplus_attempt a JOIN chain_send_intent p ON p.id=a.intent_id
 WHERE a.event_id=? AND p.body_hash=? AND p.recovery_state=? AND a.failure_json IS NOT NULL FOR UPDATE`, src.Event, hash, chainsend.RecoveryFailed)
	if err != nil {
		return "", "", err
	}
	if a.FeeBearer == fault {
		return "", "", nil
	}
	if r.State != SurplusFeeReview || r.IntentId != a.IntentId || !a.ActualNano.Valid || a.FeeBearer != "" || r.PendingNano != a.GrossNano || r.ChargedNano != a.PriorNano || fault == SurplusPayer && (a.PlatformShortfall || r.Responsibility != SurplusPayer) {
		return "", "", chainreceipt.ErrReceiveConflict
	}
	pending, charged, e := tonSurplusBalance(a, fault, a.ActualNano.Int64, 0)
	if e != nil || pending <= 0 {
		return "", "", chainreceipt.ErrReceiveMismatch
	}
	if _, e = tx.ExecCtx(ctx, "UPDATE chain_ton_surplus_attempt SET fee_bearer=? WHERE id=?", fault, a.Id); e != nil {
		return "", "", e
	}
	_, e = tx.ExecCtx(ctx, "UPDATE chain_ton_surplus_return SET state=?,pending_nano=?,charged_nano=? WHERE event_id=?", SurplusReady, pending, charged, src.Event)
	return before + " failed " + hash, fmt.Sprintf("%s fee %d total charged %d pending %d", fault, a.ActualNano.Int64, charged, pending), e
}

func tonSurplusBalance(a model.ChainTonSurplusAttempt, fault string, fee, sent int64) (int64, int64, error) {
	if fee < 0 || sent < 0 || sent > a.GrossNano {
		return 0, 0, chainsend.ErrConflict
	}
	debit := int64(0)
	if fault == SurplusPayer {
		debit = min(fee, a.BudgetNano)
	} else if fault != SurplusPlatform {
		return 0, 0, chainsend.ErrConflict
	}
	if debit > a.GrossNano-sent {
		return 0, 0, chainsend.ErrConflict
	}
	return a.GrossNano - sent - debit, a.PriorNano + debit, nil
}
