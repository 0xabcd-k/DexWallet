package backoffice

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const surplusConsentTTL = 10 * time.Minute

type SurplusKey struct {
	Signature   string
	Instruction int
}

type SurplusView struct {
	ReturnKind                                                string
	Asset                                                     string
	Incoming                                                  SurplusKey
	Collector, Wallet, Excess, Pending, Responsibility, State string
	ChargedAtoms                                              int64
	Outgoing                                                  string
	event, previous                                           int64
}

func (s *SolSurplusReturns) Find(ctx context.Context, k SurplusKey) (v SurplusView, err error) {
	if k.Instruction < 0 || k.Signature == "" || len(k.Signature) > 88 {
		return v, chainsend.ErrSolanaIntent
	}
	var id int64
	err = s.conn.QueryRowCtx(ctx, &id, `SELECT e.id FROM chain_observed_transaction x JOIN chain_transfer_event e ON e.transaction_id=x.id
 WHERE x.network=? AND x.signature=? AND e.event_kind=? AND e.instruction_index=?`, chainassets.SolanaDevnet, k.Signature, chainreceipt.SolanaInstruction, k.Instruction)
	if err != nil {
		return v, err
	}
	return surplusView(ctx, s.conn, id, false)
}

func surplusView(ctx context.Context, tx sqlx.Session, event int64, lock bool) (v SurplusView, err error) {
	origin, err := readSurplusSource(ctx, tx, event, lock)
	if err != nil {
		return v, err
	}
	r, err := readSurplusCase(ctx, tx, event, lock)
	if err != nil {
		return v, err
	}
	if r.AssetId != origin.Asset {
		return v, chainsend.ErrSolanaIntent
	}
	v = SurplusView{ReturnKind: origin.ReturnKind, Asset: origin.Asset, Incoming: SurplusKey{origin.Signature, int(origin.Position)}, Collector: origin.Collector, Wallet: origin.Wallet, Excess: origin.Excess,
		Pending: r.PendingAtoms, Responsibility: r.Responsibility, State: r.State, ChargedAtoms: r.ChargedAtoms, event: event, previous: r.PayoutId.Int64}
	if r.PayoutId.Valid {
		err = tx.QueryRowCtx(ctx, &v.Outgoing, "SELECT signature FROM solana_payout WHERE id=?", r.PayoutId.Int64)
	}
	return
}

// The wallet signs a domain-separated off-chain statement. A changed amount,
// previous attempt, fee or wallet invalidates the detached authorization.
type SurplusQuote struct {
	SurplusPricing
	FundingCap int64
	SurplusView
	Sponsor, Net                     string
	NetworkFee, TotalCap, ValidUntil int64
}

func (q SurplusQuote) Message() string {
	kind, amount := "surplus", "Original excess"
	if q.ReturnKind != "" {
		kind, amount = q.ReturnKind, "Original receipt"
	}
	if mint, ok := chainassets.SolanaTokenMint(q.Asset); ok {
		return q.tokenMessage(mint, kind, amount)
	}
	return fmt.Sprintf("DexWallet SOL %s refund v1\nNetwork: solana-devnet\nIncoming: %s/%d\nCollector: %s\nRefund wallet: %s\nSponsor: %s\nPrevious refund: %s\nResponsibility: %s\nAll amounts in lamports\n%s: %s\nPending: %s\nAlready charged: %d\nNetwork fee: %d\nCumulative payer cap including failed attempts: %d\nNet refund: %s\nValid until (Unix): %d",
		kind, q.Incoming.Signature, q.Incoming.Instruction, q.Collector, q.Wallet, q.Sponsor, q.Outgoing, q.Responsibility, amount, q.Excess, q.Pending, q.ChargedAtoms, q.NetworkFee, q.TotalCap, q.Net, q.ValidUntil)
}

func (q SurplusQuote) verify(signature string) bool {
	return verifySurplusSignature(q.Wallet, q.Message(), signature)
}

func verifySurplusSignature(address, message, signature string) bool {
	if len(address) > 44 || len(signature) > 88 || address == chainreceipt.SystemProgram {
		return false
	}
	wallet, e1 := base58.Decode(address)
	sig, e2 := base58.Decode(signature)
	return e1 == nil && e2 == nil && len(wallet) == ed25519.PublicKeySize && ed25519.Verify(wallet, []byte(message), sig)
}

func (s *SolSurplusReturns) Quote(ctx context.Context, chain *chainassets.Service, k SurplusKey, sender string) (SurplusQuote, error) {
	v, err := s.Find(ctx, k)
	if err != nil {
		return SurplusQuote{}, err
	}
	if v.State != SurplusReady {
		return SurplusQuote{}, chainsend.ErrSolanaIntent
	}
	if _, token := chainassets.SolanaTokenMint(v.Asset); token {
		price, err := chain.SurplusTokenQuote(ctx, v.Asset, sender, v.Wallet, v.Pending)
		if err != nil {
			return SurplusQuote{}, err
		}
		if price.Expires.Unix() <= time.Now().Unix() {
			return SurplusQuote{}, chainsend.ErrSolanaIntent
		}
		return surplusTerms(v, sender, price.Fee, price.Expires.Unix(), SurplusPricing{SOLUSD: price.Rate.String(), TokenUSD: price.AssetRate.String(), Funding: price.Funding})
	}
	plan, err := chain.SolSurplusTransfer(ctx, sender, v.Wallet, v.Pending, v.Responsibility == SurplusPayer)
	if err != nil {
		return SurplusQuote{}, err
	}
	return surplusTerms(v, sender, plan.Fee, time.Now().Add(surplusConsentTTL).Unix(), SurplusPricing{})
}

func (s *SolSurplusReturns) executor(chain *chainassets.Service, sender string) (*chainsend.Solana, error) {
	send, err := chainsend.NewSolana(s.conn, sender, chain, chainreceipt.New(s.conn, s.tx, chain))
	if err != nil {
		return nil, err
	}
	return send.WithSurplusReturn(s), nil
}

// Sign is used only by the isolated Devnet operator tool. No private key
// enters HTTP, database rows or the recovery worker.
func (s *SolSurplusReturns) Sign(ctx context.Context, chain *chainassets.Service, k SurplusKey, key ed25519.PrivateKey, until, operatorCap int64, consent string) (SurplusView, error) {
	return s.sign(ctx, chain, k, key, model.ChainSolSurplusConsent{ValidUntil: until, WalletSignature: consent}, operatorCap, 0)
}

func (s *SolSurplusReturns) sign(ctx context.Context, chain *chainassets.Service, k SurplusKey, key ed25519.PrivateKey, c model.ChainSolSurplusConsent, operatorCap, fundingCap int64) (SurplusView, error) {
	until, consent := c.ValidUntil, c.WalletSignature
	v, err := s.Find(ctx, k)
	if err != nil {
		return v, err
	}
	if v.State != SurplusReady {
		// Only replay the already persisted authorization. Never report a
		// different signing request as successful while funds are pending.
		var accepted bool
		if err = s.conn.QueryRowCtx(ctx, &accepted, `SELECT EXISTS(SELECT 1 FROM chain_sol_surplus_attempt
         WHERE event_id=? AND payout_id=? AND wallet_signature=? AND valid_until=?)`, v.event, v.previous, consent, until); err != nil {
			return v, err
		}
		if !accepted {
			return v, chainsend.ErrSolanaIntent
		}
		return v, nil
	}
	if len(key) != ed25519.PrivateKeySize || !key.Equal(ed25519.NewKeyFromSeed(key.Seed())) || until <= time.Now().Unix() || until > time.Now().Add(surplusConsentTTL).Unix() {
		return v, chainsend.ErrSolanaIntent
	}
	sender := base58.Encode(key.Public().(ed25519.PublicKey))
	// A standalone signature must not turn a preview into an executable return.
	if v.ReturnKind != "" && (!c.AcceptedAt.Valid || c.PreviousId != v.previous || c.Sponsor != sender) {
		return v, chainsend.ErrSolanaIntent
	}
	var q SurplusQuote
	var plan chainassets.SolReturnTransfer
	if _, token := chainassets.SolanaTokenMint(v.Asset); token {
		if !c.AcceptedAt.Valid || c.PreviousId != v.previous || c.Sponsor != sender || c.QuotedFunding > fundingCap {
			return v, chainsend.ErrSolanaIntent
		}
		q, err = surplusTerms(v, sender, c.QuotedFee, until, consentPricing(c))
		if err != nil {
			return v, err
		}
		plan, err = chain.SolReturnTransfer(ctx, v.Asset, sender, v.Wallet, q.Net)
		if err != nil {
			return v, err
		}
		if plan.Fee != q.NetworkFee || plan.Funding != q.Funding {
			return v, chainsend.ErrSolanaIntent
		}
	} else {
		plan, err = chain.SolSurplusTransfer(ctx, sender, v.Wallet, v.Pending, v.Responsibility == SurplusPayer)
		if err != nil {
			return v, err
		}
		q, err = surplusTerms(v, sender, plan.Fee, until, SurplusPricing{})
	}
	if err != nil || plan.Fee > operatorCap || !q.verify(consent) {
		return v, chainsend.ErrSolanaIntent
	}
	send, err := s.executor(chain, sender)
	if err != nil {
		return v, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		locked, e := surplusView(ctx, tx, v.event, true)
		if e != nil {
			return e
		}
		if locked != v || time.Now().Unix() >= until {
			return chainsend.ErrSolanaIntent
		}
		sig := base58.Encode(ed25519.Sign(key, plan.Message))
		id, e := send.InsertSurplusReturn(ctx, tx, v.event, v.previous, v.Asset, v.Wallet, q.Net, plan, sig)
		if e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, `INSERT INTO chain_sol_surplus_attempt(payout_id,event_id,previous_id,gross_atoms,prior_charge,quoted_fee,fee_cap,valid_until,wallet_signature,sol_usd,token_usd,quoted_funding)
      VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, id, v.event, v.previous, v.Pending, v.ChargedAtoms, plan.Fee, q.TotalCap, until, consent, q.SOLUSD, q.TokenUSD, q.Funding)
		if e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE chain_sol_surplus_return SET payout_id=?,state=? WHERE event_id=?", id, SurplusPaying, v.event)
		return e
	})
	if err != nil {
		return v, err
	}
	return s.Find(ctx, k)
}

func (s *SolSurplusReturns) Step(ctx context.Context, chain *chainassets.Service, k SurplusKey, signature string) (SurplusView, error) {
	v, err := s.Find(ctx, k)
	if err != nil {
		return v, err
	}
	if signature == "" || signature != v.Outgoing {
		return v, chainsend.ErrSolanaIntent
	}
	if v.State != SurplusPaying {
		return v, nil
	}
	p, err := pm.NewSolanaPayoutModel(s.conn).FindOne(ctx, v.previous)
	if err != nil {
		return v, err
	}
	send, err := s.executor(chain, p.Sender)
	if err != nil {
		return v, err
	}
	if _, err = send.Step(ctx, p.RequestKey); err != nil {
		return v, err
	}
	return s.Find(ctx, k)
}

func boundSurplus(ctx context.Context, tx sqlx.Session, p *pm.SolanaPayout, lock bool) (a model.ChainSolSurplusAttempt, v SurplusView, err error) {
	var event int64
	if err = tx.QueryRowCtx(ctx, &event, "SELECT event_id FROM chain_sol_surplus_attempt WHERE payout_id=?", p.Id); err != nil {
		return
	}
	v, err = surplusView(ctx, tx, event, lock)
	if err != nil {
		return
	}
	query := "SELECT * FROM chain_sol_surplus_attempt WHERE payout_id=? AND event_id=?"
	if lock {
		query += " FOR UPDATE"
	}
	err = tx.QueryRowCtx(ctx, &a, query, p.Id, event)
	if err != nil {
		return
	}
	mint, token := chainassets.SolanaTokenMint(v.Asset)
	if v.previous != p.Id || v.Outgoing != p.Signature || p.AssetId != v.Asset || p.Mint != mint || (token && p.Lamports != "0") ||
		(!token && p.CreateAta != 0) || (a.QuotedFunding > 0 && p.CreateAta != 1) || v.Wallet != p.Recipient {
		return a, v, chainsend.ErrSolanaIntent
	}
	if v.State != SurplusPaying {
		return a, v, nil
	}
	if v.Pending != a.GrossAtoms || v.ChargedAtoms != a.PriorCharge || a.NetworkFee.Valid {
		return a, v, chainsend.ErrSolanaIntent
	}
	original := v
	original.Outgoing = ""
	if a.PreviousId != 0 {
		err = tx.QueryRowCtx(ctx, &original.Outgoing, `SELECT p.signature FROM solana_payout p JOIN chain_sol_surplus_attempt last ON last.payout_id=p.id
     WHERE p.id=? AND last.event_id=? AND p.state=? AND last.fee_bearer<>''`, a.PreviousId, v.event, chainsend.SolanaFailed)
		if err != nil {
			return
		}
	}
	q, e := surplusTerms(original, p.Sender, a.QuotedFee, a.ValidUntil, attemptPricing(a))
	if e != nil || q.Net != payoutAtoms(p) || q.TotalCap != a.FeeCap || !q.verify(a.WalletSignature) {
		return a, v, chainsend.ErrSolanaIntent
	}
	return
}

func (s *SolSurplusReturns) ValidatePayout(ctx context.Context, p *pm.SolanaPayout) error {
	_, v, err := boundSurplus(ctx, s.conn, p, false)
	if err != nil {
		return err
	}
	if v.State != SurplusPaying {
		return chainsend.ErrSolanaIntent
	}
	return nil
}

func (s *SolSurplusReturns) SettlePayout(ctx context.Context, p *pm.SolanaPayout, proof chainreceipt.Receipt) error {
	t, e := proof.Transaction, proof.Event
	fee, err := strconv.ParseInt(t.FeeAtoms, 10, 64)
	if err != nil || t.Network != chainassets.SolanaDevnet || t.Signature != p.Signature || t.FeePayer != p.Sender || e.SourceOwner != p.Sender || e.RecipientOwner != p.Recipient || e.Atoms != payoutAtoms(p) || e.AssetID != p.AssetId || e.Instruction != int(p.CreateAta) || e.Mint != p.Mint {
		return chainsend.ErrSolanaIntent
	}
	return s.finish(ctx, p, fee, "")
}

func (s *SolSurplusReturns) FailPayout(ctx context.Context, p *pm.SolanaPayout, proof *chainreceipt.SolanaPayoutFailure) error {
	f := proof.Facts()
	if f.Fee > math.MaxInt64 || f.Signature != p.Signature || f.Sender != p.Sender || f.Recipient != p.Recipient || f.Atoms != payoutAtoms(p) || f.Blockhash != p.Blockhash || f.AssetID != p.AssetId || proof.EvidenceJSON() == "" {
		return chainsend.ErrSolanaIntent
	}
	return s.finish(ctx, p, int64(f.Fee), proof.EvidenceJSON())
}

func (s *SolSurplusReturns) finish(ctx context.Context, p *pm.SolanaPayout, fee int64, failure string) error {
	if fee < 0 || p.AtaFundingLamports < 0 || p.AtaFundingLamports != 0 && (p.CreateAta != 1 || failure != "") {
		return chainsend.ErrSolanaIntent
	}
	return s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		a, v, err := boundSurplus(ctx, tx, p, true)
		if err != nil {
			return err
		}
		if v.State != SurplusPaying {
			if a.NetworkFee.Valid && a.NetworkFee.Int64 == fee && a.FailureJson.Valid == (failure != "") {
				return nil
			}
			return chainsend.ErrSolanaIntent
		}
		state, status, recovery := SurplusFeeReview, chainsend.SolanaFailed, chainsend.RecoveryFailed
		charge, bearer, pending := int64(0), "", v.Pending
		if failure == "" {
			// A success is only spendable after the verified incoming event
			// has been durably recorded by the payout executor.
			var recorded bool
			if err = tx.QueryRowCtx(ctx, &recorded, `SELECT EXISTS(SELECT 1 FROM chain_observed_transaction x
              JOIN chain_transfer_event e ON e.transaction_id=x.id
              WHERE x.network=? AND x.signature=? AND x.fee_payer=? AND x.fee_atoms=? AND e.asset_id=?
                AND e.event_kind=? AND e.instruction_index=? AND e.mint=? AND e.source_owner=? AND e.recipient_owner=? AND e.amount_atoms=?)`,
				chainassets.SolanaDevnet, p.Signature, p.Sender, strconv.FormatInt(fee, 10), p.AssetId, chainreceipt.SolanaInstruction, p.CreateAta, p.Mint, p.Sender, p.Recipient, payoutAtoms(p)); err != nil {
				return err
			}
			if !recorded {
				return chainsend.ErrSolanaIntent
			}
			sent, err := strconv.ParseUint(payoutAtoms(p), 10, 64)
			if err != nil {
				return err
			}
			bearer = v.Responsibility
			charge, err = surplusCharge(a, v.Asset, bearer, fee, p.AtaFundingLamports)
			if err != nil {
				return err
			}
			pending, err = remainingAtoms(v.Pending, sent, charge)
			if err != nil {
				return err
			}
			state, status, recovery = SurplusReturned, chainsend.SolanaConfirmed, chainsend.RecoveryConfirmed
			// If the network charged less than its quote the difference is
			// still owed. Never retry a principal already proven delivered.
			if pending != "0" {
				state = SurplusResidual
			}
		}
		result, err := tx.ExecCtx(ctx, `UPDATE solana_payout SET state=?,ata_funding_lamports=?,recovery_state=?,recovery_lease_until=NULL,recovery_checked_at=UTC_TIMESTAMP(6),recovery_error=''
 WHERE id=? AND signature=? AND state IN (?,?)`, status, p.AtaFundingLamports, recovery, p.Id, p.Signature, chainsend.Signed, chainsend.Submitted)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return chainsend.ErrSolanaIntent
		}
		_, err = tx.ExecCtx(ctx, "UPDATE chain_sol_surplus_attempt SET network_fee=?,failure_json=?,fee_bearer=? WHERE payout_id=?", fee, sql.NullString{String: failure, Valid: failure != ""}, bearer, a.PayoutId)
		if err != nil {
			return err
		}
		_, err = tx.ExecCtx(ctx, "UPDATE chain_sol_surplus_return SET state=?,charged_atoms=charged_atoms+?,pending_atoms=? WHERE event_id=?", state, charge, pending, v.event)
		return err
	})
}
