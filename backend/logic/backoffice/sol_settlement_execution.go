package backoffice

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	pm "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	SettlementPaying     = "paying"
	SettlementFeeReview  = "fee_review"
	SettlementRetryReady = "retry_ready"
	SettlementSettled    = "settled"
	SettlementFailed     = "failed"
)

// The API and the background scanner hold no private key. Only the isolated
// Devnet tool supplies one, for one previously requested quote.
type SolSettlements struct{ svc *Service }

func (s *Service) SolSettlements() *SolSettlements { return &SolSettlements{s} }

func NewDevnetSolSettlements(db *sql.DB, secret string) (*SolSettlements, error) {
	s, err := settlementExecutionService(db, secret)
	if err != nil {
		return nil, err
	}
	return s.SolSettlements(), nil
}

func settlementExecutionService(db *sql.DB, secret string) (*Service, error) {
	conn := sqlx.NewSqlConnFromDB(db)
	s := &Service{store: &store{conn: conn}, tx: transaction.New(db), accounts: account.New(am.NewUserAccountModel(conn)), codecs: map[Realm]*idcodec.Codec{}}
	for realm, kind := range map[Realm]idcodec.Kind{SolSettlementRealm: idcodec.MerchantSolSettlement, SolSettlementQuoteRealm: idcodec.MerchantSolSettlementQuote} {
		codec, err := idcodec.New(secret, kind)
		if err != nil {
			return nil, err
		}
		s.codecs[realm] = codec
	}
	return s, nil
}

func (s *SolSettlements) Find(ctx context.Context, idx string) (SolSettlement, error) {
	r, e := s.svc.readSolSettlement(ctx, idx)
	if e == nil && r.Network != chainassets.SolanaDevnet {
		return SolSettlement{}, chainsend.ErrSolanaIntent
	}
	return r, e
}

func (s *SolSettlements) sender(chain *chainassets.Service, sender string) (*chainsend.Solana, error) {
	conn := s.svc.store.conn
	executor, err := chainsend.NewSolana(conn, sender, chain, chainreceipt.New(conn, s.svc.tx, chain))
	if err != nil {
		return nil, err
	}
	return executor.WithMerchantSettlement(s), nil
}

func settlementSignable(r SolSettlement, previous string) bool {
	if r.Network != chainassets.SolanaDevnet || !settlementAsset(r.AssetId) || !r.AcceptedQuoteId.Valid || !r.RequestedAt.Valid || !time.Now().Before(r.ExpiresAt) {
		return false
	}
	if previous == "" {
		return r.State == SettlementRequested && !r.PayoutId.Valid
	}
	return r.State == SettlementRetryReady && r.PayoutSignature == previous
}

func (s *SolSettlements) Sign(ctx context.Context, chain *chainassets.Service, idx, quoteIdx, previous string, key ed25519.PrivateKey, limit int64) (SolSettlement, error) {
	return s.SignWithFundingLimit(ctx, chain, idx, quoteIdx, previous, key, limit, 0)
}

func (s *SolSettlements) SignWithFundingLimit(ctx context.Context, chain *chainassets.Service, idx, quoteIdx, previous string, key ed25519.PrivateKey, limit, fundingLimit int64) (SolSettlement, error) {
	r, err := s.Find(ctx, idx)
	if err != nil {
		return r, err
	}
	if quoteIdx == "" || !s.svc.matchesSettlementQuote(r, quoteIdx) || len(key) != ed25519.PrivateKeySize || !key.Equal(ed25519.NewKeyFromSeed(key.Seed())) || base58.Encode(key.Public().(ed25519.PublicKey)) != r.Sender {
		return r, errors.New("original Devnet settlement treasury and accepted quote required")
	}
	if previous == "" && r.PayoutId.Valid {
		return r, nil
	}
	if !settlementSignable(r, previous) {
		return r, errors.New("settlement requires an unexpired requested quote or proven nonpayment")
	}
	atoms := settlementAtoms(r)
	plan, err := chain.SolReturnTransfer(ctx, r.AssetId, r.Sender, r.Recipient, atoms)
	if err != nil {
		return r, err
	}
	remaining := r.FeeCapLamports - r.UsedFeeLamports
	if plan.Fee <= 0 || plan.Fee > limit || plan.Fee > remaining {
		return r, fmt.Errorf("SOL settlement needs %d lamports, operator limit %d, remaining merchant limit %d", plan.Fee, limit, remaining)
	}
	if !settlementPlanAllowed(r, plan) || plan.Funding > fundingLimit {
		return r, fmt.Errorf("token settlement needs %d lamports for ATA, operator limit %d, merchant limit %d", plan.Funding, fundingLimit, r.FundingCapLamports)
	}
	sender, err := s.sender(chain, r.Sender)
	if err != nil {
		return r, err
	}
	err = s.svc.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.svc.store.session(tx)
		if e := m.lockSettlementOwner(ctx, r.MerchantId); e != nil {
			return e
		}
		locked, e := m.lockSolSettlement(ctx, r.Id)
		if e != nil {
			return e
		}
		if !sameSettlementTerms(r, locked) {
			return chainsend.ErrSolanaIntent
		}
		if locked.PayoutId != r.PayoutId && locked.PayoutId.Valid {
			return nil
		}
		if e = m.verifySettlementHold(ctx, locked); e != nil {
			return e
		}
		if _, e = verifySettlementConsent(ctx, tx, locked); e != nil {
			return e
		}
		if !settlementSignable(locked, previous) || !settlementPlanAllowed(locked, plan) {
			return chainsend.ErrSolanaIntent
		}
		sig := base58.Encode(ed25519.Sign(key, plan.Message))
		if sig == previous {
			return errors.New("retry requires a fresh Devnet blockhash")
		}
		id, e := sender.InsertMerchantSettlement(ctx, tx, r.AcceptedQuoteId.Int64, r.PayoutId.Int64, r.AssetId, r.Recipient, atoms, plan, sig)
		if e != nil {
			return e
		}
		if _, e = tx.ExecCtx(ctx, "INSERT INTO merchant_sol_settlement_attempt(payout_id,settlement_id,quote_id,blockhash_slot) VALUES(?,?,?,?)", id, r.Id, r.AcceptedQuoteId.Int64, plan.BlockhashSlot); e != nil {
			return e
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement SET state=?,payout_id=?,payout_signature=? WHERE id=?", SettlementPaying, id, sig, r.Id)
		return e
	})
	if err != nil {
		return r, err
	}
	return s.Find(ctx, idx)
}

func matchesSettlementPayout(r SolSettlement, p *pm.SolanaPayout) bool {
	if !r.PayoutId.Valid || r.PayoutId.Int64 != p.Id || r.PayoutSignature != p.Signature || r.Network != chainassets.SolanaDevnet ||
		p.AssetId != r.AssetId || p.Sender != r.Sender || p.Recipient != r.Recipient || p.AtaFundingLamports < 0 || (p.AtaFundingLamports > 0 && p.CreateAta != 1) {
		return false
	}
	switch r.AssetId {
	case chainassets.SolanaDevnetSOL:
		return p.Lamports == settlementAtoms(r) && p.CreateAta == 0 && p.Mint == "" && p.TokenAtoms == ""
	default:
		// Recovery binds the original mint even if the configured fixture has changed.
		mint, ok := chainassets.SolanaTokenMint(r.AssetId)
		return ok && p.Mint == mint && p.Lamports == "0" && p.TokenAtoms == settlementAtoms(r) && (p.CreateAta == 0 || p.CreateAta == 1)
	}
}

func (s *SolSettlements) ValidatePayout(ctx context.Context, p *pm.SolanaPayout) error {
	var r SolSettlement
	if err := s.svc.store.conn.QueryRowCtx(ctx, &r, settlementSelect+` JOIN merchant_sol_settlement_attempt a ON a.settlement_id=s.id AND a.quote_id=s.accepted_quote_id AND a.payout_id=s.payout_id WHERE s.payout_id=? AND a.outcome=?`, p.Id, solAttemptPending); err != nil {
		return err
	}
	if r.State != SettlementPaying || !matchesSettlementPayout(r, p) {
		return chainsend.ErrSolanaIntent
	}
	return nil
}
