package chainsend

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const withdrawalPrefix = "usd-withdrawal:"

func SolanaWithdrawalKey(orderID int64) string {
	return withdrawalPrefix + strconv.FormatInt(orderID, 10)
}

// SettleWithdrawal is called only with a finalized, verified, durably recorded receipt.
type SettleWithdrawal func(context.Context, *model.SolanaPayout, chainreceipt.Receipt) error

type FailWithdrawal func(context.Context, *model.SolanaPayout, *chainreceipt.SolanaPayoutFailure) error

func (s *Solana) WithWithdrawalSettlement(settle SettleWithdrawal, failed FailWithdrawal) *Solana {
	s.settleWithdrawal, s.failWithdrawal = settle, failed
	return s
}

func (r *SolanaRecovery) WithWithdrawalSettlement(settle SettleWithdrawal, failed FailWithdrawal) *SolanaRecovery {
	r.executor.WithWithdrawalSettlement(settle, failed)
	return r
}

func WithdrawalMessage(assetID, sender, recipient, atoms, blockhash string, createATA bool) ([]byte, error) {
	if assetID == chainassets.SolanaDevnetSOL {
		if createATA {
			return nil, ErrSolanaIntent
		}
		return SolanaPayoutMessage(sender, recipient, atoms, blockhash)
	}
	mint, ok := chainassets.SolanaTokenMint(assetID)
	if !ok {
		return nil, ErrSolanaIntent
	}
	t, err := solanaspl.New(sender, recipient, mint, atoms, createATA)
	if err != nil {
		return nil, err
	}
	return t.Message(blockhash)
}

// InsertSignedWithdrawal joins the business order's transaction. The scanner cannot
// see the signature until the corresponding hold becomes irrevocable in that same commit.
func (s *Solana) InsertSignedWithdrawal(ctx context.Context, tx sqlx.Session, orderID int64, assetID, sender, recipient, atoms string, block chainassets.SolanaBlock, sig string, createATA bool) (int64, error) {
	if err := transaction.RequireSession(ctx, tx); err != nil {
		return 0, err
	}
	if sender != s.sender || orderID <= 0 || block.LastValidBlockHeight <= 0 || s.settleWithdrawal == nil {
		return 0, ErrSolanaIntent
	}
	return s.insertSignedTransfer(ctx, tx, SolanaWithdrawalKey(orderID), assetID, recipient, atoms, block, sig, createATA)
}
func (s *Solana) insertSignedTransfer(ctx context.Context, tx sqlx.Session, key, assetID, recipient, atoms string, block chainassets.SolanaBlock, sig string, createATA bool) (int64, error) {
	row := &model.SolanaPayout{RequestKey: key, AssetId: assetID, Sender: s.sender, Recipient: recipient, Lamports: atoms, Blockhash: block.Blockhash}
	if mint, ok := chainassets.SolanaTokenMint(assetID); ok {
		if createATA {
			row.CreateAta = 1
		}
		row.Mint = mint
		row.TokenAtoms = atoms
		row.Lamports = "0"
	} else if assetID != chainassets.SolanaDevnetSOL || createATA {
		return 0, ErrSolanaIntent
	}
	msg, err := payoutMessage(row)
	if err != nil {
		return 0, err
	}
	row.MessageHash = solanaDigest(msg)
	if _, err = s.signedWire(row, sig); err != nil {
		return 0, err
	}
	return s.insertSignedPayout(ctx, tx, row, block, sig)
}

// InsertSignedReturn commits the wire in the same transaction as the refund case and fee hold.
func (s *Solana) InsertSignedReturn(ctx context.Context, tx sqlx.Session, caseID, previousPayoutID int64, assetID, recipient, atoms string, block chainassets.SolanaBlock, sig string, createATA bool) (int64, error) {
	if err := transaction.RequireSession(ctx, tx); err != nil {
		return 0, err
	}
	if caseID <= 0 || previousPayoutID < 0 || block.LastValidBlockHeight <= 0 {
		return 0, ErrSolanaIntent
	}
	key := SolanaReturnKey(caseID)
	if previousPayoutID > 0 {
		key += fmt.Sprintf(":%d", previousPayoutID)
	}
	if _, token := chainassets.SolanaTokenMint(assetID); assetID != chainassets.SolanaDevnetSOL && !token {
		return 0, ErrSolanaIntent
	}
	return s.insertSignedTransfer(ctx, tx, key, assetID, recipient, atoms, block, sig, createATA)
}

// ValidateSignedPayout verifies the stored signature against the reconstructed single payout message.
func (s *Solana) ValidateSignedPayout(p *model.SolanaPayout) error {
	_, err := s.signedWire(p, p.Signature)
	return err
}
func SolanaReturnKey(caseID int64) string {
	return "combined-sol-return:" + strconv.FormatInt(caseID, 10)
}
func (s *Solana) insertSignedPayout(ctx context.Context, tx sqlx.Session, row *model.SolanaPayout, block chainassets.SolanaBlock, sig string) (int64, error) {
	result, err := tx.ExecCtx(ctx, "INSERT INTO solana_payout (request_key,sender,recipient,lamports,asset_id,mint,token_atoms,create_ata,blockhash,last_valid_height,message_hash,signature,state) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)",
		row.RequestKey, row.Sender, row.Recipient, row.Lamports, row.AssetId, row.Mint, row.TokenAtoms, row.CreateAta, block.Blockhash, block.LastValidBlockHeight, row.MessageHash, sig, Signed)
	if err != nil {
		return 0, fmt.Errorf("reserve signed payout %s: %w", row.RequestKey, err)
	}
	return result.LastInsertId()
}

// Before withdrawals existed, operators could choose any valid request key.
// Only the persisted order reference makes a matching key a financial withdrawal.
func (s *Solana) boundWithdrawal(ctx context.Context, row *model.SolanaPayout) (bool, error) {
	if !strings.HasPrefix(row.RequestKey, withdrawalPrefix) {
		return false, nil
	}
	var bound bool
	err := s.conn.QueryRowCtx(ctx, &bound, "SELECT EXISTS(SELECT 1 FROM usd_withdrawal WHERE solana_payout_id=?)", row.Id)
	return bound, err
}
