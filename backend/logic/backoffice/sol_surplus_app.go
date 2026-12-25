package backoffice

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// A collection request has an original wallet, but no payer account. This
// proof is account-bound and cannot authorize any transfer or fee.
type SurplusAccess struct {
	Asset             string
	Wallet, Signature string
	Until             int64
}

const surplusReadWindow = 5 * time.Minute

func (a SurplusAccess) assetID() string {
	if a.Asset == "" {
		return chainassets.SolanaDevnetSOL
	}
	return a.Asset
}

func (a SurplusAccess) Message(userIdx string) string {
	if mint, token := chainassets.SolanaTokenMint(a.assetID()); token {
		return fmt.Sprintf("DexWallet %s surplus inquiry v1\nNetwork: solana-devnet\nMint: %s\nAccount: %s\nWallet: %s\nRead refunds and request quotes only. No payment or fee authorization.\nValid until (Unix): %d", surplusTokenLabel(a.assetID()), mint, userIdx, a.Wallet, a.Until)
	}
	return fmt.Sprintf("DexWallet SOL surplus inquiry v1\nNetwork: solana-devnet\nAccount: %s\nWallet: %s\nRead refunds and request quotes only. No payment or fee authorization.\nValid until (Unix): %d", userIdx, a.Wallet, a.Until)
}

func (s *Service) checkSurplusAccess(actor user.Actor, a SurplusAccess) error {
	if !s.localPaymentsEnabled {
		return apperror.New(apperror.ServiceUnavailable, nil)
	}
	idx, err := s.Idx(Product, actor.UserID)
	if err != nil {
		return err
	}
	now := time.Now()
	if len(a.Asset) > 96 {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	_, token := chainassets.SolanaTokenMint(a.assetID())
	if (a.assetID() != chainassets.SolanaDevnetSOL && !token) || actor.UserID <= 0 || a.Until <= now.Unix() || a.Until > now.Add(surplusReadWindow+30*time.Second).Unix() || !verifySurplusSignature(a.Wallet, a.Message(idx), a.Signature) {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	return nil
}

type AppSurplus struct {
	ExecutionEnabled bool
	LastFunding      int64
	SurplusView
	EventIdx, QuoteIdx string
	LastFee            sql.NullInt64
	Sent               string
	Quote              *SurplusQuote
}

type appSurplusRow struct {
	ReturnKind  string        `db:"return_kind"`
	LastFunding int64         `db:"actual_funding"`
	Funding     int64         `db:"quoted_funding"`
	SolUSD      string        `db:"sol_usd"`
	TokenUSD    string        `db:"token_usd"`
	Event       int64         `db:"event_id"`
	Incoming    string        `db:"signature"`
	Position    int           `db:"instruction_index"`
	Wallet      string        `db:"source_owner"`
	Collector   string        `db:"recipient_owner"`
	Excess      string        `db:"excess_atoms"`
	Pending     string        `db:"pending"`
	Charged     int64         `db:"charged"`
	State       string        `db:"return_state"`
	Fault       string        `db:"fault"`
	Previous    int64         `db:"previous_id"`
	Outgoing    string        `db:"outgoing"`
	Amount      string        `db:"sent_atoms"`
	Fee         sql.NullInt64 `db:"network_fee"`
	Sponsor     string        `db:"sponsor"`
	QuotedFee   int64         `db:"quoted_fee"`
	Until       int64         `db:"valid_until"`
}

const walletSurplusSQL = `SELECT z.return_kind,z.event_id,x.signature,e.instruction_index,e.source_owner,e.recipient_owner,z.excess_atoms,
 COALESCE(r.pending_atoms,z.excess_atoms) pending,COALESCE(r.charged_atoms,0) charged,
 COALESCE(r.state,?) return_state,COALESCE(r.responsibility,'') fault,COALESCE(r.payout_id,0) previous_id,
 COALESCE(p.signature,'') outgoing,COALESCE(IF(p.mint='',p.lamports,p.token_atoms),'') sent_atoms,a.network_fee,
 COALESCE(p.ata_funding_lamports,0) actual_funding,COALESCE(c.quoted_funding,0) quoted_funding,
 COALESCE(c.sol_usd,'') sol_usd,COALESCE(c.token_usd,'') token_usd,
 COALESCE(c.sponsor,'') sponsor,COALESCE(c.quoted_fee,0) quoted_fee,COALESCE(c.valid_until,0) valid_until
 FROM chain_receipt_surplus z JOIN chain_transfer_event e ON e.id=z.event_id
 JOIN chain_observed_transaction x ON x.id=e.transaction_id
 LEFT JOIN chain_sol_surplus_return r ON r.event_id=z.event_id
 LEFT JOIN chain_sol_surplus_attempt a ON a.payout_id=r.payout_id
 LEFT JOIN solana_payout p ON p.id=r.payout_id
 LEFT JOIN chain_sol_surplus_consent c ON c.event_id=z.event_id AND c.previous_id=COALESCE(r.payout_id,0) AND c.accepted_at IS NOT NULL
 WHERE x.network=? AND e.asset_id=? AND e.mint=? AND e.event_kind=? AND e.source_owner=?`

func (s *Service) unappliedRefundEnabled(asset string) bool {
	switch asset {
	case chainassets.SolanaDevnetSOL:
		return s.solUnappliedRefunds
	case chainassets.SolanaDevnetUSDC:
		return s.usdcUnappliedRefunds
	default:
		return asset != "" && asset == s.surplusTestUSDTAsset && s.usdtUnappliedRefunds
	}
}

func (s *Service) ListSolSurplus(ctx context.Context, actor user.Actor, access SurplusAccess, page int64) ([]AppSurplus, bool, error) {
	if err := s.checkSurplusAccess(actor, access); err != nil {
		return nil, false, err
	}
	if page < 1 || page > 1000000 {
		return nil, false, apperror.New(apperror.InvalidArgument, nil)
	}
	var rows []appSurplusRow
	mint, _ := chainassets.SolanaTokenMint(access.assetID())
	err := s.store.conn.QueryRowsCtx(ctx, &rows, walletSurplusSQL+" ORDER BY z.event_id DESC LIMIT ? OFFSET ?", SurplusReview, chainassets.SolanaDevnet, access.assetID(), mint, chainreceipt.SolanaInstruction, access.Wallet, PageSize+1, (page-1)*PageSize)
	if err != nil {
		return nil, false, err
	}
	more := len(rows) > PageSize
	if more {
		rows = rows[:PageSize]
	}
	items := make([]AppSurplus, 0, len(rows))
	for _, r := range rows {
		idx, err := s.Idx(TransferEventRealm, r.Event)
		if err != nil {
			return nil, false, err
		}
		v := SurplusView{ReturnKind: r.ReturnKind, Asset: access.assetID(), Incoming: SurplusKey{r.Incoming, r.Position}, Collector: r.Collector, Wallet: r.Wallet, Excess: r.Excess, Pending: r.Pending, Responsibility: r.Fault,
			State: r.State, ChargedAtoms: r.Charged, Outgoing: r.Outgoing, event: r.Event, previous: r.Previous}
		item := AppSurplus{ExecutionEnabled: v.ReturnKind != "" && s.unappliedRefundEnabled(v.Asset), SurplusView: v, EventIdx: idx, LastFee: r.Fee, LastFunding: r.LastFunding}
		if v.State == SurplusReady && r.Until > time.Now().Unix() {
			q, err := surplusTerms(v, r.Sponsor, r.QuotedFee, r.Until, SurplusPricing{SOLUSD: r.SolUSD, TokenUSD: r.TokenUSD, Funding: r.Funding})
			if err != nil {
				return nil, false, err
			}
			item.Quote = &q
			item.State = SurplusAuthorized
		}
		if v.State == SurplusResidual || v.State == SurplusReturned {
			item.Sent = r.Amount
		}
		items = append(items, item)
	}
	return items, more, nil
}

func surplusConsent(ctx context.Context, tx sqlx.Session, event int64, lock bool) (c model.ChainSolSurplusConsent, err error) {
	q := "SELECT * FROM chain_sol_surplus_consent WHERE event_id=?"
	if lock {
		q += " FOR UPDATE"
	}
	err = tx.QueryRowCtx(ctx, &c, q, event)
	return
}

func appSurplusError(err error) error {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return apperror.New(apperror.NotFound, nil)
	case errors.Is(err, chainsend.ErrSolanaIntent), errors.Is(err, chainsend.ErrConflict):
		return apperror.New(apperror.Conflict, err)
	default:
		return err
	}
}

// Fetch fees without holding database locks. An already accepted, unexpired
// authorization cannot be displaced by a quote on another device.
func (s *Service) QuoteSolSurplus(ctx context.Context, chain *chainassets.Service, actor user.Actor, access SurplusAccess, eventIdx string) (AppSurplus, error) {
	var out AppSurplus
	if err := s.checkSurplusAccess(actor, access); err != nil {
		return out, err
	}
	id, err := s.Decode(TransferEventRealm, eventIdx)
	if err != nil {
		return out, apperror.New(apperror.InvalidArgument, err)
	}
	v, err := surplusView(ctx, s.store.conn, id, false)
	if err != nil {
		return out, appSurplusError(err)
	}
	if v.Wallet != access.Wallet || v.Asset != access.assetID() {
		return out, apperror.New(apperror.NotFound, nil)
	}
	if v.State != SurplusReady || !s.surplusAssetEnabled(v.Asset) {
		return out, apperror.New(apperror.Conflict, nil)
	}
	sponsor, err := chain.SurplusSponsor(ctx, actor.UserID, v.Asset)
	if err != nil {
		return out, err
	}
	q, err := s.SolSurplusReturns().Quote(ctx, chain, v.Incoming, sponsor)
	if errors.Is(err, chainassets.ErrSurplusTooSmall) {
		return out, apperror.New(apperror.InsufficientBalance, err)
	}
	if err != nil {
		return out, apperror.New(apperror.ServiceUnavailable, err)
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return out, err
	}
	quoteIdx := hex.EncodeToString(nonce[:])
	out = AppSurplus{SurplusView: q.SurplusView, EventIdx: eventIdx, QuoteIdx: quoteIdx, Quote: &q, ExecutionEnabled: q.ReturnKind != "" && s.unappliedRefundEnabled(q.Asset)}
	if q.ReturnKind != "" && !out.ExecutionEnabled {
		return out, nil
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if _, e := s.users.CheckActorInSession(ctx, tx, actor); e != nil {
			return e
		}
		locked, e := surplusView(ctx, tx, id, true)
		if e != nil {
			return e
		}
		if locked != q.SurplusView || locked.Wallet != access.Wallet || access.Until <= time.Now().Unix() || q.ValidUntil <= time.Now().Unix() {
			return chainsend.ErrSolanaIntent
		}
		old, e := surplusConsent(ctx, tx, id, true)
		if errors.Is(e, sql.ErrNoRows) {
			_, e = tx.ExecCtx(ctx, `INSERT INTO chain_sol_surplus_consent(event_id,user_id,previous_id,quote_idx,sponsor,quoted_fee,valid_until,sol_usd,token_usd,quoted_funding) VALUES(?,?,?,?,?,?,?,?,?,?)`,
				id, actor.UserID, locked.previous, quoteIdx, sponsor, q.NetworkFee, q.ValidUntil, q.SOLUSD, q.TokenUSD, q.Funding)
			return e
		}
		if e != nil {
			return e
		}
		if old.AcceptedAt.Valid && old.PreviousId == locked.previous && old.ValidUntil > time.Now().Unix() {
			return chainsend.ErrSolanaIntent
		}
		_, e = tx.ExecCtx(ctx, `UPDATE chain_sol_surplus_consent SET user_id=?,previous_id=?,quote_idx=?,sponsor=?,quoted_fee=?,valid_until=?,sol_usd=?,token_usd=?,quoted_funding=?,wallet_signature='',accepted_at=NULL WHERE event_id=?`,
			actor.UserID, locked.previous, quoteIdx, sponsor, q.NetworkFee, q.ValidUntil, q.SOLUSD, q.TokenUSD, q.Funding, id)
		return e
	})
	if err != nil {
		return out, appSurplusError(err)
	}
	return out, nil
}

func consentPricing(c model.ChainSolSurplusConsent) SurplusPricing {
	return SurplusPricing{SOLUSD: c.SolUsd, TokenUSD: c.TokenUsd, Funding: c.QuotedFunding}
}

func (s *Service) AuthorizeSolSurplus(ctx context.Context, actor user.Actor, eventIdx, quoteIdx, signature string, acceptFunding bool) (AppSurplus, error) {
	var out AppSurplus
	if !s.localPaymentsEnabled {
		return out, apperror.New(apperror.ServiceUnavailable, nil)
	}
	id, err := s.Decode(TransferEventRealm, eventIdx)
	if err != nil || len(quoteIdx) != 32 || signature == "" || len(signature) > 88 {
		return out, apperror.New(apperror.InvalidArgument, err)
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if _, e := s.users.CheckActorInSession(ctx, tx, actor); e != nil {
			return e
		}
		v, e := surplusView(ctx, tx, id, true)
		if e != nil {
			return e
		}
		if v.ReturnKind != "" && !s.unappliedRefundEnabled(v.Asset) {
			return apperror.New(apperror.ServiceUnavailable, nil)
		}
		c, e := surplusConsent(ctx, tx, id, true)
		if e != nil {
			return e
		}
		if c.UserId != actor.UserID || c.QuoteIdx != quoteIdx {
			return sql.ErrNoRows
		}
		if c.AcceptedAt.Valid && c.WalletSignature != signature {
			return chainsend.ErrSolanaIntent
		}
		if v.State != SurplusReady || !s.surplusAssetEnabled(v.Asset) || c.PreviousId != v.previous || c.ValidUntil <= time.Now().Unix() {
			return chainsend.ErrSolanaIntent
		}
		q, e := surplusTerms(v, c.Sponsor, c.QuotedFee, c.ValidUntil, consentPricing(c))
		if e != nil || acceptFunding != (v.Responsibility == SurplusPayer && q.Funding > 0) || !q.verify(signature) {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		out = AppSurplus{ExecutionEnabled: v.ReturnKind != "" && s.unappliedRefundEnabled(v.Asset), SurplusView: v, EventIdx: eventIdx, Quote: &q}
		out.State = SurplusAuthorized
		if c.AcceptedAt.Valid {
			return nil
		}
		_, e = tx.ExecCtx(ctx, "UPDATE chain_sol_surplus_consent SET wallet_signature=?,accepted_at=UTC_TIMESTAMP(6) WHERE event_id=?", signature, id)
		return e
	})
	return out, appSurplusError(err)
}

// Only the isolated operator has a signing key. Rebuild the transfer with
// current fees and verify the original signature again before persisting.
func (s *SolSurplusReturns) SignAccepted(ctx context.Context, chain *chainassets.Service, k SurplusKey, key ed25519.PrivateKey, operatorCap, fundingCap int64) (SurplusView, error) {
	v, err := s.Find(ctx, k)
	if err != nil {
		return v, err
	}
	c, err := surplusConsent(ctx, s.conn, v.event, false)
	if err != nil {
		return v, err
	}
	if !c.AcceptedAt.Valid || (v.State == SurplusReady && v.previous != c.PreviousId) {
		return v, chainsend.ErrSolanaIntent
	}
	return s.sign(ctx, chain, k, key, c, operatorCap, fundingCap)
}
