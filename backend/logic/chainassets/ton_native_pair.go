package chainassets

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// ReadTONNativePair is a testnet observation by two public transaction hashes
// when the message index is unavailable. The hashes only locate evidence.
// RecordNativeWithdrawal still verifies the signed body, message link, exact
// amount, recipient and finality. This method never submits a message.
func (s *Service) ReadTONNativePair(ctx context.Context, senderTx, recipientTx string) (TONEvidence, error) {
	return s.readTONPair(ctx, senderTx, recipientTx, "")
}

// ReadTONJettonPair recovers a token transfer even if the message or
// trace-by-hash index is unavailable. Only the full matching trace can settle.
func (s *Service) ReadTONJettonPair(ctx context.Context, senderTx, recipientTx, recipient string) (TONEvidence, error) {
	if recipient == "" {
		return TONEvidence{}, invalid("missing TON recipient")
	}
	return s.readTONPair(ctx, senderTx, recipientTx, recipient)
}

func (s *Service) readTONPair(ctx context.Context, senderTx, recipientTx, recipient string) (TONEvidence, error) {
	var evidence TONEvidence
	for _, h := range []string{senderTx, recipientTx} {
		if _, err := hex.DecodeString(h); err != nil || len(h) != 64 {
			return evidence, invalid("expected TON transaction hash in hex")
		}
	}
	n, ep, err := s.tonTestnet()
	if err != nil {
		return evidence, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	read := s.tonReader(ctx, n, ep)
	if err = read("/api/v2/getMasterchainInfo", nil, nil, &evidence.Masterchain); err != nil {
		return evidence, fmt.Errorf("TON masterchain head: %w", err)
	}
	if err = checkTONTestnet(evidence.Masterchain); err != nil {
		return evidence, err
	}
	root, err := readTONTransaction(read, senderTx, &evidence.Parent)
	if err != nil {
		return evidence, err
	}
	last, err := readTONTransaction(read, recipientTx, &evidence.Transaction)
	if err != nil {
		return evidence, err
	}
	evidence.Block, err = readTONMasterShard(read, last.Block, last.MCSeqno)
	if err != nil || recipient == "" {
		return evidence, err
	}
	master, owner, err := allowedTONJetton(n, TONDepositTestMaster, recipient)
	if err != nil {
		return evidence, err
	}
	_, sender, err := allowedTONJetton(n, master, root.Account)
	if err != nil || root.Now <= 0 {
		return evidence, invalid("invalid Jetton dispatch")
	}
	if err = read("/api/v3/runGetMethod", nil, tonWalletQuery(master, sender), &evidence.SenderWallet); err != nil {
		return evidence, err
	}
	if err = read("/api/v3/runGetMethod", nil, tonWalletQuery(master, owner), &evidence.Wallet); err != nil {
		return evidence, err
	}
	// The account and time only locate candidates. Keep the original trace,
	// including its completeness flags, all edges, fees and wallet balances.
	query := url.Values{"account": {sender}, "start_utime": {strconv.FormatInt(root.Now-1, 10)}, "end_utime": {strconv.FormatInt(root.Now+1, 10)}, "include_actions": {"false"}, "limit": {"2"}}
	var raw json.RawMessage
	if err = read("/api/v3/traces", query, nil, &raw); err != nil {
		return evidence, err
	}
	evidence.Dispatch, evidence.Parent = evidence.Parent, nil
	err = selectJettonTrace(&evidence, root.Hash, raw)
	return evidence, err
}

func tonTxHex(h string) string {
	if raw, err := base64.StdEncoding.DecodeString(h); err == nil && len(raw) == 32 {
		return hex.EncodeToString(raw)
	}
	if _, err := hex.DecodeString(h); err == nil && len(h) == 64 {
		return strings.ToLower(h)
	}
	return ""
}

// Re-read by transaction hash. A trace is only a locator, not a substitute
// for the wallet's own transaction page.
func readTONTransaction(read tonReadFunc, h string, out *json.RawMessage) (tonAccountStep, error) {
	hash := tonTxHex(h)
	if hash == "" {
		return tonAccountStep{}, invalid("invalid TON transaction hash")
	}
	if err := read("/api/v3/transactions", url.Values{"hash": {hash}, "limit": {"2"}}, nil, out); err != nil {
		return tonAccountStep{}, fmt.Errorf("TON transaction %s: %w", hash, err)
	}
	var page struct {
		Transactions []tonAccountStep `json:"transactions"`
	}
	if json.Unmarshal(*out, &page) != nil || len(page.Transactions) != 1 || tonTxHex(page.Transactions[0].Hash) != hash {
		return tonAccountStep{}, invalid("missing, ambiguous or mismatched TON transaction")
	}
	return page.Transactions[0], nil
}

func readTONMasterShard(read tonReadFunc, block tonSendBlockRef, masterSeqno int64) (json.RawMessage, error) {
	if block.Workchain == nil || *block.Workchain != 0 || block.Seqno <= 0 || masterSeqno <= 0 {
		return nil, invalid("invalid TON recipient block")
	}
	// Avoid the same shard index as the standard lookup. Select the exact
	// recipient block from the masterchain reference and keep its raw evidence.
	var raw json.RawMessage
	if err := read("/api/v3/masterchainBlockShards", url.Values{"seqno": {strconv.FormatInt(masterSeqno, 10)}}, nil, &raw); err != nil {
		return nil, fmt.Errorf("TON masterchain block %d: %w", masterSeqno, err)
	}
	var page struct {
		Blocks []json.RawMessage `json:"blocks"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, err
	}
	var matched []json.RawMessage
	for _, r := range page.Blocks {
		var b tonSendBlockRef
		if err := json.Unmarshal(r, &b); err != nil {
			return nil, err
		}
		if b.Workchain != nil && *b.Workchain == *block.Workchain && b.Seqno == block.Seqno && b.Shard == block.Shard {
			matched = append(matched, r)
		}
	}
	if len(matched) != 1 {
		return nil, invalid("missing or ambiguous TON recipient block")
	}
	page.Blocks = matched
	return json.Marshal(page)
}

func selectJettonTrace(e *TONEvidence, root string, raw json.RawMessage) error {
	var page struct {
		Traces []json.RawMessage `json:"traces"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return err
	}
	var matched json.RawMessage
	for _, r := range page.Traces {
		var tr tonAccountTrace
		if err := json.Unmarshal(r, &tr); err != nil {
			return err
		}
		if tr.ID != root {
			continue
		}
		if matched != nil {
			return invalid("ambiguous TON token trace")
		}
		matched = r
		tx, err := tr.child(root)
		if err != nil {
			return err
		}
		e.Parent, err = json.Marshal(map[string][]json.RawMessage{"transactions": {tr.Transactions[tx]}})
		if err != nil {
			return err
		}
	}
	if matched == nil {
		return invalid("missing sending Jetton wallet")
	}
	page.Traces = []json.RawMessage{matched}
	var err error
	e.Trace, err = json.Marshal(page)
	return err
}
