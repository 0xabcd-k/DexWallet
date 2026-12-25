package backoffice

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/paymentreview"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	actionPrepareSolSupplement  = "prepare_sol_supplement"
	actionPrepareBaseSupplement = "prepare_base_supplement"
	actionPrepareTONSupplement  = "prepare_ton_supplement"
)

func (s *Service) supplementEnabled(network, asset string) bool {
	return network == chainassets.TONTestnet && chainassets.IsTONWithdrawalAsset(asset) ||
		network == chainassets.BaseSepolia && chainassets.IsBaseWithdrawalAsset(asset) ||
		network == chainassets.SolanaDevnet && s.surplusAssetEnabled(asset)
}

func verifySupplement(network, wallet, publicKey, message, signature string) bool {
	if network == chainassets.TONTestnet {
		return verifyTONSurplus(wallet, publicKey, message, signature)
	}
	if network == chainassets.BaseSepolia {
		return verifyBaseSurplus(wallet, message, signature)
	}
	return network == chainassets.SolanaDevnet && verifySurplusSignature(wallet, message, signature)
}

type ReceiptSupplementPayment struct {
	EventIdx, Signature, Atoms string
	Instruction                int64
}

type ReceiptSupplement struct {
	RequestIdx, ProposalIdx, MerchantIdx string
	Asset, Wallet, Collector, TotalAtoms string
	Memo                                 string
	First, Second                        ReceiptSupplementPayment
	Confirmed                            bool
}

// Preserve the original native SOL statements byte for byte. Token statements
// name the exact mint and precision, including the project test token.
func supplementHeader(asset, action string) string {
	switch asset {
	case chainassets.TONTestnetNative:
		return fmt.Sprintf("DexWallet TON %s v1\nNetwork: ton-testnet (-3)\nDecimals: 9", action)
	case chainassets.TONDepositTestUSDT:
		return fmt.Sprintf("DexWallet TON test USDT %s v1\nNetwork: ton-testnet (-3)\nMaster: %s\nDecimals: 6", action, chainassets.TONDepositTestMaster)
	case chainassets.BaseSepoliaETH:
		return fmt.Sprintf("DexWallet ETH %s v1\nNetwork: base-sepolia (%d)\nDecimals: 18", action, chainassets.BaseSepoliaChainID)
	case baseusdc.AssetID:
		return fmt.Sprintf("DexWallet USDC %s v1\nNetwork: base-sepolia (%d)\nContract: %s\nDecimals: 6", action, chainassets.BaseSepoliaChainID, strings.ToLower(baseusdc.SepoliaContract))
	}
	if mint, token := chainassets.SolanaTokenMint(asset); token {
		return fmt.Sprintf("DexWallet %s %s v1\nNetwork: solana-devnet\nMint: %s\nDecimals: 6", surplusTokenLabel(asset), action, mint)
	}
	return "DexWallet SOL " + action + " v1\nNetwork: solana-devnet"
}

func SupplementInquiry(idx, wallet, asset string, until int64) string {
	return fmt.Sprintf("%s\nAccount: %s\nWallet: %s\nRead paired receipts only. No allocation, payment or fee authorization.\nValid until (Unix): %d", supplementHeader(asset, "supplement inquiry"), idx, wallet, until)
}

func (v ReceiptSupplement) Message(idx string, until int64) string {
	memo := ""
	if v.Memo != "" {
		memo = "\nMemo: " + v.Memo
	}
	unit := "lamports"
	if v.Asset != chainassets.SolanaDevnetSOL {
		unit = "atoms"
	}
	return fmt.Sprintf("%s\nAccount: %s\nWallet: %s\nCollector: %s%s\nMerchant: %s\nRequest: %s\nProposal: %s\nFirst: %s %s %d %s\nSecond: %s %s %d %s\nTotal %s: %s\nApply these two receipts only. No new transfer or fee.\nValid until (Unix): %d",
		supplementHeader(v.Asset, "supplement"), idx, v.Wallet, v.Collector, memo, v.MerchantIdx, v.RequestIdx, v.ProposalIdx,
		v.First.EventIdx, v.First.Signature, v.First.Instruction, v.First.Atoms,
		v.Second.EventIdx, v.Second.Signature, v.Second.Instruction, v.Second.Atoms, unit, v.TotalAtoms, until)
}

func supplementError(err error) error {
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, chainreceipt.ErrReceiveMismatch) || errors.Is(err, chainreceipt.ErrReceiveConflict) {
		return apperror.New(apperror.Conflict, err)
	}
	return err
}

func lockReceiveRequest(ctx context.Context, tx sqlx.Session, id int64) (*model.ChainReceiveRequest, error) {
	var r model.ChainReceiveRequest
	err := tx.QueryRowCtx(ctx, &r, "SELECT * FROM chain_receive_request WHERE id=? FOR UPDATE", id)
	return &r, err
}

func (s *Service) PrepareSolSupplement(ctx context.Context, actor Actor, in ReceiptMatch, secondIdx string) error {
	return s.prepareSupplement(ctx, actor, chainassets.SolanaDevnet, in, secondIdx)
}
func (s *Service) PrepareBaseSupplement(ctx context.Context, actor Actor, in ReceiptMatch, secondIdx string) error {
	return s.prepareSupplement(ctx, actor, chainassets.BaseSepolia, in, secondIdx)
}

func (s *Service) PrepareTONSupplement(ctx context.Context, actor Actor, in ReceiptMatch, secondIdx string) error {
	return s.prepareSupplement(ctx, actor, chainassets.TONTestnet, in, secondIdx)
}

// Proposing a pair has no effect on attribution. Only the original payer can
// bind it. A new handoff invalidates the old pair and permits a new proposal.
func (s *Service) prepareSupplement(ctx context.Context, actor Actor, network string, in ReceiptMatch, secondIdx string) error {
	action := actionPrepareSolSupplement
	if network == chainassets.BaseSepolia {
		action = actionPrepareBaseSupplement
	} else if network == chainassets.TONTestnet {
		action = actionPrepareTONSupplement
	}
	if actor.Realm != Admin {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	if !s.localPaymentsEnabled {
		return apperror.New(apperror.ServiceUnavailable, nil)
	}
	in.Reason = strings.TrimSpace(in.Reason)
	request, e1 := s.Decode(ReceiveRequestRealm, in.RequestIdx)
	first, e2 := s.Decode(TransferEventRealm, in.EventIdx)
	second, e3 := s.Decode(TransferEventRealm, secondIdx)
	if e1 != nil || e2 != nil || e3 != nil || first == second || !reasonOK(in.Reason) || in.Revision < 0 || len(in.Signature) > 88 || in.Signature == "" {
		return apperror.New(apperror.InvalidArgument, nil)
	}
	target := &Account{Id: first}
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, err := s.check(ctx, m, actor, true, true); err != nil {
			return err
		}
		q, err := lockReceiveRequest(ctx, tx, request)
		if err != nil {
			return err
		}
		if !s.supplementEnabled(network, q.AssetId) {
			return chainreceipt.ErrReceiveMismatch
		}
		if network == chainassets.SolanaDevnet || network == chainassets.BaseSepolia || network == chainassets.TONTestnet {
			// Keep the original receipt visible for recovery and failure
			// review until the platform transaction has been resolved.
			var pending bool
			if err = tx.QueryRowCtx(ctx, &pending, "SELECT EXISTS(SELECT 1 FROM chain_receipt_shortfall WHERE request_id=? AND state IN (?,?))", request, ShortfallSubmitted, ShortfallFeeReview); err != nil {
				return err
			}
			if pending {
				return chainreceipt.ErrReceiveConflict
			}
		}
		parts, err := chainreceipt.LockSupplementParts(ctx, tx, network, q, first, second)
		if err != nil {
			return err
		}
		if parts[0].Signature != in.Signature {
			return chainreceipt.ErrReceiveMismatch
		}
		if err = checkReceiptRevision(ctx, tx, first, in.Signature, in.Revision); err != nil {
			return err
		}
		secondRevision, err := receiptRevision(ctx, tx, second, parts[1].Signature)
		if err != nil {
			return err
		}
		var old model.ChainReceiptSupplement
		err = tx.QueryRowCtx(ctx, &old, "SELECT * FROM chain_receipt_supplement WHERE request_id=? FOR UPDATE", request)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			if old.Network != network || old.ConfirmedAt.Valid {
				return chainreceipt.ErrReceiveConflict
			}
			var active bool
			if err = tx.QueryRowCtx(ctx, &active, "SELECT EXISTS(SELECT 1 FROM chain_receipt_supplement p WHERE p.request_id=? AND "+supplementCurrent+")", request); err != nil {
				return err
			}
			if active {
				if old.FirstEventId == first && old.SecondEventId == second {
					return nil
				}
				return chainreceipt.ErrReceiveConflict
			}
		}
		var nonce [16]byte
		if _, err = rand.Read(nonce[:]); err != nil {
			return err
		}
		proposal := hex.EncodeToString(nonce[:])
		if old.RequestId != 0 {
			_, err = tx.ExecCtx(ctx, `UPDATE chain_receipt_supplement SET first_event_id=?,second_event_id=?,first_revision=?,second_revision=?,proposal_idx=? WHERE request_id=?`, first, second, in.Revision, secondRevision, proposal, request)
		} else {
			_, err = tx.ExecCtx(ctx, `INSERT INTO chain_receipt_supplement(first_event_id,second_event_id,first_revision,second_revision,proposal_idx,request_id,network) VALUES(?,?,?,?,?,?,?)`, first, second, in.Revision, secondRevision, proposal, request, network)
		}
		if err != nil {
			return err
		}
		after := fmt.Sprintf("%s %s v%d %s v%d %s", in.RequestIdx, in.EventIdx, in.Revision, secondIdx, secondRevision, proposal)
		return s.audit(ctx, m, actor, action, TransferEventRealm, target, old.ProposalIdx, after, in.Reason, ResultSuccess)
	})
	if err != nil {
		return s.failure(ctx, actor, action, TransferEventRealm, target, in.Reason, supplementError(err))
	}
	return nil
}

// The transfer event ID identifies one immutable signature and instruction.
const supplementCurrent = `NOT EXISTS (SELECT 1 FROM merchant_sol_evidence_review rv WHERE rv.attempt_kind='` + paymentreview.Receipt + `' AND
 ((rv.source_id=p.first_event_id AND rv.revision>p.first_revision) OR (rv.source_id=p.second_event_id AND rv.revision>p.second_revision)))`

const supplementDetails = `SELECT p.*,q.asset_id,q.beneficiary_id,q.payer_owner,q.payment_reference,a.owner collector,q.amount_atoms,
 f.amount_atoms first_amount,f.instruction_index first_position,x.signature first_signature,
 t.amount_atoms second_amount,t.instruction_index second_position,y.signature second_signature
 FROM chain_receipt_supplement p JOIN chain_receive_request q ON q.id=p.request_id
 JOIN chain_receive_address a ON a.id=q.address_id AND a.network=p.network
 JOIN chain_transfer_event f ON f.id=p.first_event_id JOIN chain_observed_transaction x ON x.id=f.transaction_id
 JOIN chain_transfer_event t ON t.id=p.second_event_id JOIN chain_observed_transaction y ON y.id=t.transaction_id`

type supplementRow struct {
	model.ChainReceiptSupplement
	Memo            string `db:"payment_reference"`
	Asset           string `db:"asset_id"`
	Merchant        int64  `db:"beneficiary_id"`
	Wallet          string `db:"payer_owner"`
	Collector       string `db:"collector"`
	Total           string `db:"amount_atoms"`
	FirstAmount     string `db:"first_amount"`
	FirstPosition   int64  `db:"first_position"`
	FirstSignature  string `db:"first_signature"`
	SecondAmount    string `db:"second_amount"`
	SecondPosition  int64  `db:"second_position"`
	SecondSignature string `db:"second_signature"`
}

func (s *Service) supplementView(r supplementRow) (v ReceiptSupplement, err error) {
	v = ReceiptSupplement{Asset: r.Asset, Memo: r.Memo, ProposalIdx: r.ProposalIdx, Wallet: r.Wallet, Collector: r.Collector, TotalAtoms: r.Total, Confirmed: r.ConfirmedAt.Valid,
		First:  ReceiptSupplementPayment{Signature: r.FirstSignature, Instruction: r.FirstPosition, Atoms: r.FirstAmount},
		Second: ReceiptSupplementPayment{Signature: r.SecondSignature, Instruction: r.SecondPosition, Atoms: r.SecondAmount}}
	if v.RequestIdx, err = s.Idx(ReceiveRequestRealm, r.RequestId); err != nil {
		return
	}
	if v.MerchantIdx, err = s.Idx(MerchantProfile, r.Merchant); err != nil {
		return
	}
	if v.First.EventIdx, err = s.Idx(TransferEventRealm, r.FirstEventId); err != nil {
		return
	}
	v.Second.EventIdx, err = s.Idx(TransferEventRealm, r.SecondEventId)
	return
}

func validSupplementTime(until int64) bool {
	now := time.Now()
	return until > now.Unix() && until <= now.Add(surplusReadWindow+30*time.Second).Unix()
}

func (s *Service) ListSolSupplements(ctx context.Context, actor user.Actor, wallet, asset, signature string, until, page int64) ([]ReceiptSupplement, bool, error) {
	return s.listSupplements(ctx, actor, chainassets.SolanaDevnet, wallet, asset, "", signature, until, page)
}

func (s *Service) ListBaseSupplements(ctx context.Context, actor user.Actor, wallet, asset, signature string, until, page int64) ([]ReceiptSupplement, bool, error) {
	return s.listSupplements(ctx, actor, chainassets.BaseSepolia, wallet, asset, "", signature, until, page)
}

func (s *Service) ListTONSupplements(ctx context.Context, actor user.Actor, wallet, asset, publicKey, signature string, until, page int64) ([]ReceiptSupplement, bool, error) {
	return s.listSupplements(ctx, actor, chainassets.TONTestnet, wallet, asset, publicKey, signature, until, page)
}

func (s *Service) listSupplements(ctx context.Context, actor user.Actor, network, wallet, asset, publicKey, signature string, until, page int64) ([]ReceiptSupplement, bool, error) {
	if !s.localPaymentsEnabled {
		return nil, false, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if page < 1 || page > 1000000 {
		return nil, false, apperror.New(apperror.InvalidArgument, nil)
	}
	idx, err := s.Idx(Product, actor.UserID)
	if err != nil {
		return nil, false, err
	}
	if network == chainassets.SolanaDevnet && asset == "" {
		asset = chainassets.SolanaDevnetSOL
	}
	if len(asset) > 96 {
		return nil, false, apperror.New(apperror.InvalidArgument, nil)
	}
	_, token := chainassets.SolanaTokenMint(asset)
	validAsset := s.supplementEnabled(network, asset) || network == chainassets.SolanaDevnet && token
	if !validAsset || actor.UserID <= 0 || !validSupplementTime(until) || !verifySupplement(network, wallet, publicKey, SupplementInquiry(idx, wallet, asset, until), signature) {
		return nil, false, apperror.New(apperror.PermissionDenied, nil)
	}
	var rows []supplementRow
	err = s.store.conn.QueryRowsCtx(ctx, &rows, supplementDetails+` WHERE p.network=? AND q.payer_owner=? AND q.asset_id=? AND (
	 (? AND p.confirmed_at IS NULL AND q.matched_event_id IS NULL AND `+supplementCurrent+`) OR
	 (p.confirmed_at IS NOT NULL AND q.matched_event_id=p.first_event_id))
	 ORDER BY p.confirmed_at IS NULL DESC,p.request_id DESC LIMIT ? OFFSET ?`, network, wallet, asset, s.supplementEnabled(network, asset), PageSize+1, (page-1)*PageSize)
	if err != nil {
		return nil, false, err
	}
	more := len(rows) > PageSize
	if more {
		rows = rows[:PageSize]
	}
	items := make([]ReceiptSupplement, 0, len(rows))
	for _, r := range rows {
		v, err := s.supplementView(r)
		if err != nil {
			return nil, false, err
		}
		items = append(items, v)
	}
	return items, more, nil
}

func (s *Service) ConfirmSolSupplement(ctx context.Context, actor user.Actor, requestIdx, proposal, signature string, until int64) (ReceiptSupplement, error) {
	return s.confirmSupplement(ctx, actor, chainassets.SolanaDevnet, requestIdx, proposal, "", signature, until)
}

func (s *Service) ConfirmBaseSupplement(ctx context.Context, actor user.Actor, requestIdx, proposal, signature string, until int64) (ReceiptSupplement, error) {
	return s.confirmSupplement(ctx, actor, chainassets.BaseSepolia, requestIdx, proposal, "", signature, until)
}

func (s *Service) ConfirmTONSupplement(ctx context.Context, actor user.Actor, requestIdx, proposal, publicKey, signature string, until int64) (ReceiptSupplement, error) {
	return s.confirmSupplement(ctx, actor, chainassets.TONTestnet, requestIdx, proposal, publicKey, signature, until)
}

func (s *Service) confirmSupplement(ctx context.Context, actor user.Actor, network, requestIdx, proposal, publicKey, signature string, until int64) (ReceiptSupplement, error) {
	var out ReceiptSupplement
	if !s.localPaymentsEnabled {
		return out, apperror.New(apperror.ServiceUnavailable, nil)
	}
	id, err := s.Decode(ReceiveRequestRealm, requestIdx)
	if err != nil || len(proposal) != 32 || len(signature) > 132 || signature == "" {
		return out, apperror.New(apperror.InvalidArgument, err)
	}
	idx, err := s.Idx(Product, actor.UserID)
	if err != nil {
		return out, err
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if _, e := s.users.CheckActorInSession(ctx, tx, actor); e != nil {
			return e
		}
		q, e := lockReceiveRequest(ctx, tx, id)
		if e != nil {
			return e
		}
		var r supplementRow
		if e = tx.QueryRowCtx(ctx, &r, supplementDetails+" WHERE p.request_id=? AND p.proposal_idx=? AND p.network=? FOR UPDATE", id, proposal, network); e != nil {
			return e
		}
		if out, e = s.supplementView(r); e != nil {
			return e
		}
		if out.Confirmed {
			if r.UserId.Int64 == actor.UserID && r.WalletPublicKey == publicKey && r.WalletSignature == signature && r.SignedUntil == until && q.MatchedEventId.Int64 == r.FirstEventId {
				return nil
			}
			return chainreceipt.ErrReceiveConflict
		}
		if !s.supplementEnabled(network, q.AssetId) {
			return chainreceipt.ErrReceiveMismatch
		}
		if !validSupplementTime(until) || !verifySupplement(network, r.Wallet, publicKey, out.Message(idx, until), signature) {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		if _, e = chainreceipt.LockSupplementParts(ctx, tx, network, q, r.FirstEventId, r.SecondEventId); e != nil {
			return e
		}
		if e = checkReceiptRevision(ctx, tx, r.FirstEventId, r.FirstSignature, r.FirstRevision); e != nil {
			return e
		}
		if e = checkReceiptRevision(ctx, tx, r.SecondEventId, r.SecondSignature, r.SecondRevision); e != nil {
			return e
		}
		res, e := tx.ExecCtx(ctx, `UPDATE chain_receive_request SET matched_event_id=? WHERE id=? AND matched_event_id IS NULL`, r.FirstEventId, id)
		if e != nil {
			return e
		}
		if n, e := res.RowsAffected(); e != nil {
			return e
		} else if n != 1 {
			return chainreceipt.ErrReceiveConflict
		}
		res, e = tx.ExecCtx(ctx, `UPDATE chain_receipt_supplement SET user_id=?,wallet_public_key=?,wallet_signature=?,signed_until=?,confirmed_at=UTC_TIMESTAMP(6)
		 WHERE request_id=? AND confirmed_at IS NULL AND UNIX_TIMESTAMP()<?`, actor.UserID, publicKey, signature, until, id, until)
		if e != nil {
			return e
		}
		if n, e := res.RowsAffected(); e != nil {
			return e
		} else if n != 1 {
			return chainreceipt.ErrReceiveConflict
		}
		out.Confirmed = true
		return nil
	})
	return out, supplementError(err)
}
