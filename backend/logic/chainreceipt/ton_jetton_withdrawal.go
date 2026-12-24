package chainreceipt

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"strconv"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/xssnick/tonutils-go/address"
)

type TONJettonWithdrawalCost struct {
	SenderTx, RecipientTx, NetworkNano, FundingNano, PlatformStorageNano string
	evidence                                                             string
	BodyHash, Atoms                                                      string
}

func (c TONJettonWithdrawalCost) Evidence() string { return c.evidence }

type jettonWithdrawalSource interface {
	ReadTONJettonWithdrawalEvidence(context.Context, string, string) (chainassets.TONEvidence, error)
}

// RecordJettonWithdrawal verifies both delivery and the treasury refund before recording a credit.
func (s *TONService) RecordJettonWithdrawal(ctx context.Context, r TONJettonSentRequest, wallet TONWithdrawalWallet) (TONSentStored, TONJettonWithdrawalCost, error) {
	src, ok := s.verifier.source.(jettonWithdrawalSource)
	if !ok {
		return TONSentStored{}, TONJettonWithdrawalCost{}, ErrUnsupported
	}
	e, err := src.ReadTONJettonWithdrawalEvidence(ctx, r.BodyHash, r.Recipient)
	if err != nil {
		return TONSentStored{}, TONJettonWithdrawalCost{}, err
	}
	return s.recordJettonWithdrawalProof(ctx, r, wallet, e)
}

func (s *TONService) recordJettonWithdrawalProof(ctx context.Context, r TONJettonSentRequest, wallet TONWithdrawalWallet, e chainassets.TONEvidence) (TONSentStored, TONJettonWithdrawalCost, error) {
	if len(e.Dispatch) > 0 && nullOrAbsent(e.Parent) {
		sender, err := tonOneTransaction(e.Dispatch)
		if err != nil {
			return TONSentStored{}, TONJettonWithdrawalCost{}, err
		}
		if sender.Out != nil && len(*sender.Out) == 0 {
			err = verifySkippedJetton(r, wallet, e, sender)
			return TONSentStored{}, TONJettonWithdrawalCost{}, observedTONWithdrawal(err)
		}
	}
	receipt, cost, msg, err := verifyJettonWithdrawal(r, e)
	var gap *jettonRefundHistoryNeeded
	if errors.As(err, &gap) {
		history, ok := s.verifier.source.(interface {
			ReadTONJettonWalletHistory(context.Context, string, uint64, uint64, int64) (*chainassets.TONJettonWalletHistory, error)
		})
		if ok {
			e.JettonHistory, err = history.ReadTONJettonWalletHistory(ctx, r.Wallet, gap.start, gap.end, gap.mcBefore)
			if err == nil {
				receipt, cost, msg, err = verifyJettonWithdrawal(r, e)
			}
		}
	}

	if err != nil {
		if len(e.Dispatch) > 0 {
			err = observedTONWithdrawal(err)
		}
		return TONSentStored{}, TONJettonWithdrawalCost{}, err
	}
	stored, err := s.store.record(ctx, receipt)
	return TONSentStored{Stored: stored, SenderHash: cost.SenderTx, MessageHash: msg}, cost, err
}

// StoredJettonWithdrawal rechecks the completed order's archived trace and canonical credit.
func (s *TONService) StoredJettonWithdrawal(ctx context.Context, r TONJettonSentRequest, raw string) (TONSentStored, TONJettonWithdrawalCost, error) {
	var e chainassets.TONEvidence
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		return TONSentStored{}, TONJettonWithdrawalCost{}, bad("invalid archived Jetton withdrawal evidence")
	}
	receipt, cost, msg, err := verifyJettonWithdrawal(r, e)
	if err != nil {
		return TONSentStored{}, TONJettonWithdrawalCost{}, err
	}
	tx, err := model.NewChainObservedTransactionModel(s.store.conn).FindOneByNetworkSignature(ctx, chainassets.TONTestnet, cost.RecipientTx)
	if err != nil {
		return TONSentStored{}, TONJettonWithdrawalCost{}, err
	}
	event, err := model.NewChainTransferEventModel(s.store.conn).FindOneByTransactionIdEventKindInstructionIndex(ctx, tx.Id, TONJetton, 0)
	if err != nil {
		return TONSentStored{}, TONJettonWithdrawalCost{}, err
	}
	if transactionFacts(tx) != receipt.Transaction || eventFacts(event) != receipt.Event {
		return TONSentStored{}, TONJettonWithdrawalCost{}, ErrConflict
	}
	return TONSentStored{Stored: Stored{Receipt: receipt, Reused: true}, SenderHash: cost.SenderTx, MessageHash: msg}, cost, nil
}

type jettonWithdrawalStep struct {
	tx   tonTransaction
	cost tonCostTx
}

func (s jettonWithdrawalStep) delta() *big.Int {
	in := new(big.Int)
	if s.tx.In.Source != "" {
		in, _ = tonNumber(s.tx.In.Value, 120, false)
	}
	for _, m := range *s.tx.Out {
		v, _ := tonNumber(m.Value, 120, false)
		in.Sub(in, v)
	}
	return in.Sub(in, tonStepCost(s.tx))
}

func (s jettonWithdrawalStep) checkBalances() error {
	before, err := s.cost.Before.amount(s.cost.Original)
	if err != nil {
		return err
	}
	after, err := s.cost.After.amount(s.cost.End)
	if err != nil {
		return err
	}
	if after.Sub(after, before).Cmp(s.delta()) != 0 {
		return bad("Jetton balance change differs from fees and message values")
	}
	return nil
}

func withdrawalTraceSteps(rawTrace json.RawMessage, rootHash string, head int64) (map[string]jettonWithdrawalStep, error) {
	var page struct{ Traces *[]tonCenterTrace }
	if len(rawTrace) == 0 {
		return nil, ErrUnconfirmed
	}
	if json.Unmarshal(rawTrace, &page) != nil || page.Traces == nil || len(*page.Traces) > 1 {
		return nil, bad("ambiguous Jetton withdrawal trace")
	}
	if len(*page.Traces) == 0 {
		return nil, ErrUnconfirmed
	}
	tr := (*page.Traces)[0]
	if !isFalse(tr.Incomplete) || tr.Info.State != "complete" || tr.Info.Pending == nil || *tr.Info.Pending != 0 {
		return nil, ErrUnconfirmed
	}
	traceID, err := tonHash(tr.ID)
	if err != nil || traceID != rootHash || (tr.Info.Count < 3 || tr.Info.Count > 5) || len(tr.Transactions) != tr.Info.Count {
		return nil, bad("unexpected Jetton withdrawal trace")
	}
	steps := map[string]jettonWithdrawalStep{}
	for k, raw := range tr.Transactions {
		var step jettonWithdrawalStep
		h, err := tonHash(k)
		if err != nil || json.Unmarshal(raw, &step.tx) != nil || json.Unmarshal(raw, &step.cost) != nil {
			return nil, bad("malformed Jetton trace step")
		}
		tx := &step.tx
		if err = normalizeTONTransaction(chainassets.TONTestnet, tx, h == rootHash); err != nil {
			return nil, err
		}
		if tx.TraceID != rootHash || tx.Hash != h || *tx.Block.Workchain != 0 {
			return nil, ErrConflict
		}
		if tx.MCSeqno > head {
			return nil, ErrUnconfirmed
		}
		if _, found := steps[h]; found {
			return nil, ErrConflict
		}
		steps[h] = step
	}
	return steps, nil
}

func verifyJettonWithdrawal(r TONJettonSentRequest, e chainassets.TONEvidence) (Receipt, TONJettonWithdrawalCost, string, error) {
	asset := chainassets.Asset{ID: chainassets.TONDepositTestUSDT, Contract: chainassets.TONDepositTestMaster, Origin: chainassets.TestFixture, Decimals: 6}
	return verifyJettonWithdrawalEvidence(r, asset, e)
}

func verifyJettonWithdrawalEvidence(r TONJettonSentRequest, asset chainassets.Asset, e chainassets.TONEvidence) (Receipt, TONJettonWithdrawalCost, string, error) {
	var zero TONJettonWithdrawalCost
	if r.AssetID != asset.ID || r.Master != asset.Contract || r.AttachTON != strconv.FormatInt(chainassets.TONJettonTransferNano, 10) || r.ForwardTON != "1" {
		return Receipt{}, zero, "", ErrInvalidRequest
	}
	// A downstream transaction can already be indexed while its bounce or
	// refund is still pending. Wait for the full trace before classifying it.
	if len(e.Dispatch) == 0 || len(e.Trace) == 0 {
		return Receipt{}, zero, "", ErrUnconfirmed
	}
	dispatch, err := tonOneTransaction(e.Dispatch)
	if err != nil {
		return Receipt{}, zero, "", err
	}
	rootHash, err := tonHash(dispatch.Hash)
	if err != nil {
		return Receipt{}, zero, "", err
	}
	head, err := tonFinalHead(chainassets.TONTestnet, e.Masterchain)
	if err != nil {
		return Receipt{}, zero, "", err
	}
	steps, err := withdrawalTraceSteps(e.Trace, rootHash, head)
	if err != nil {
		return Receipt{}, zero, "", err
	}
	if len(e.Parent) == 0 || len(e.Transaction) == 0 {
		return Receipt{}, zero, "", ErrUnconfirmed
	}
	if err := matchJettonTracePages(e, steps); err != nil {
		return Receipt{}, zero, "", err
	}
	switch len(steps) {
	case 3:
		return Receipt{}, zero, "", verifyJettonInventoryBounce(r, e, steps)
	case 4:
		return Receipt{}, zero, "", verifyJettonRecipientBounce(r, e, steps)
	}
	receipt, _, msg, err := verifyTONJettonSent(r, asset, e)
	if err != nil {
		return Receipt{}, zero, "", err
	}
	parent, err := tonOneTransaction(e.Parent)
	if err != nil {
		return Receipt{}, zero, "", err
	}
	parentHash, err := tonHash(parent.Hash)
	if err != nil {
		return Receipt{}, zero, "", err
	}
	root, mid, recv := steps[rootHash], steps[parentHash], steps[receipt.Transaction.Signature]
	if root.tx.In == nil || mid.tx.In == nil || recv.tx.In == nil || root.tx.Account != r.Sender || root.tx.In.Content.Hash != r.BodyHash || mid.tx.Account != r.Wallet || recv.tx.In.Hash != msg ||
		len(*root.tx.Out) != 1 || len(*mid.tx.Out) != 1 || len(*recv.tx.Out) != 2 || !tonRelayChild(root.tx, mid.tx, true) || !tonRelayChild(mid.tx, recv.tx, true) {
		return Receipt{}, zero, "", ErrConflict
	}
	if recv.tx.In.Init == nil {
		return Receipt{}, zero, "", bad("missing receiving Jetton StateInit")
	}
	init, err := tonCell(recv.tx.In.Init.Body)
	ih, he := tonHash(recv.tx.In.Init.Hash)
	if err != nil || he != nil || ih != hex.EncodeToString(init.Hash()) || ih != strings.TrimPrefix(recv.tx.Account, "0:") {
		return Receipt{}, zero, "", bad("wrong Jetton StateInit")
	}
	from, err := address.ParseRawAddr(r.Sender)
	if err != nil {
		return Receipt{}, zero, "", ErrInvalidRequest
	}
	atoms, err := tonNumber(r.Atoms, 120, true)
	if err != nil {
		return Receipt{}, zero, "", err
	}
	query, err := strconv.ParseUint(r.QueryID, 10, 64)
	if err != nil {
		return Receipt{}, zero, "", err
	}
	internal, notice, excess := chainassets.TONJettonReceiptBodies(query, atoms, from, from)
	if recv.tx.In.Content.Hash != hex.EncodeToString(internal.Hash()) {
		return Receipt{}, zero, "", ErrConflict
	}
	var refund, notify jettonWithdrawalStep
	for h, step := range steps {
		if h == rootHash || h == parentHash || h == receipt.Transaction.Signature {
			continue
		}
		t := step.tx
		if !tonRelayChild(recv.tx, t, false) || len(*t.Out) != 0 || t.In.Init != nil {
			return Receipt{}, zero, "", ErrConflict
		}
		switch {
		case t.Account == r.Sender && t.In.Content.Hash == hex.EncodeToString(excess.Hash()) && t.In.Value != "0":
			err = tonNativeCredit(t)
			refund = step
		case t.Account == r.Recipient && t.In.Content.Hash == hex.EncodeToString(notice.Hash()) && t.In.Value == "1":
			err = tonCredit(t, true)
			notify = step
		default:
			return Receipt{}, zero, "", ErrConflict
		}
		if err != nil {
			return Receipt{}, zero, "", err
		}
	}
	if refund.tx.In == nil || notify.tx.In == nil {
		return Receipt{}, zero, "", ErrConflict
	}
	fee, funding, storage, err := withdrawalJettonFees(root, mid, recv, refund)
	if err != nil {
		return Receipt{}, zero, "", err
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return Receipt{}, zero, "", err
	}
	return receipt, TONJettonWithdrawalCost{SenderTx: rootHash, RecipientTx: receipt.Transaction.Signature, NetworkNano: fee.String(), FundingNano: funding.String(), PlatformStorageNano: storage.String(), evidence: string(raw), BodyHash: r.BodyHash, Atoms: r.Atoms}, msg, nil
}

func withdrawalJettonFees(root, mid, recv, refund jettonWithdrawalStep) (network, reserve, platformStorage *big.Int, err error) {
	for _, step := range []jettonWithdrawalStep{mid, recv} {
		if err := step.checkBalances(); err != nil {
			return nil, nil, nil, err
		}
	}
	treasury, err := treasuryWithdrawalDelta(root, refund)
	if err != nil {
		return nil, nil, nil, err
	}
	storage, err := withdrawalPlatformStorage(root, mid, refund)
	if err != nil {
		return nil, nil, nil, err
	}
	funding := recv.delta()
	if funding.Sign() < 0 {
		funding.SetInt64(0)
	}
	fee := new(big.Int).Neg(treasury)
	fee.Sub(fee, mid.delta()).Sub(fee, storage).Sub(fee, big.NewInt(1)).Sub(fee, funding)
	if fee.Sign() <= 0 {
		return nil, nil, nil, bad("invalid Jetton withdrawal fee")
	}
	return fee, funding, storage, nil
}

func matchJettonTracePages(e chainassets.TONEvidence, steps map[string]jettonWithdrawalStep) error {
	for i, raw := range []json.RawMessage{e.Dispatch, e.Parent, e.Transaction} {
		tx, err := tonOneTransaction(raw)
		if err != nil {
			return err
		}
		if err = normalizeTONTransaction(chainassets.TONTestnet, &tx, i == 0); err != nil {
			return err
		}
		// Marshaling also compacts the raw bounce phase of archived transactions.
		page, err := json.Marshal(tx)
		if err != nil {
			return err
		}
		trace, err := json.Marshal(steps[tx.Hash].tx)
		if err != nil {
			return err
		}
		if !bytes.Equal(page, trace) {
			return bad("trace differs from the verified transfer")
		}
	}
	return nil
}

func treasuryWithdrawalDelta(root, refund jettonWithdrawalStep) (*big.Int, error) {
	// TON Center can omit intermediate balances when both treasury steps are in one trace.
	// Linked account states allow their combined delta to be checked against the two endpoints.
	treasury := new(big.Int).Add(root.delta(), refund.delta())
	if root.cost.After.Hash != "" && root.cost.After.Hash == refund.cost.Before.Hash {
		if _, err := tonHash(root.cost.After.Hash); err != nil {
			return nil, err
		}
		before, err := root.cost.Before.amount(root.cost.Original)
		if err != nil {
			return nil, err
		}
		after, err := refund.cost.After.amount(refund.cost.End)
		if err != nil {
			return nil, err
		}
		if after.Sub(after, before).Cmp(treasury) != 0 {
			return nil, bad("treasury net debit differs from trace")
		}
	} else {
		for _, step := range []jettonWithdrawalStep{root, refund} {
			if err := step.checkBalances(); err != nil {
				return nil, err
			}
		}
	}
	return treasury, nil
}

func withdrawalPlatformStorage(steps ...jettonWithdrawalStep) (*big.Int, error) {
	storage := new(big.Int)
	for _, step := range steps {
		n, err := tonNumber(step.cost.Description.Storage.Collected, 120, false)
		total, _ := tonNumber(step.tx.TotalFees, 120, false)
		if err != nil || n.Cmp(total) > 0 || step.cost.Original != "active" || step.cost.End != "active" {
			return nil, bad("invalid platform Jetton storage fee")
		}
		storage.Add(storage, n)
	}
	return storage, nil
}
