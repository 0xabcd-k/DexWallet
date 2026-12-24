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
	var sender, rootHash string
	var dispatchTime int64
	var block tonSendBlockRef
	var masterSeqno int64
	for _, item := range []struct {
		hash string
		raw  *json.RawMessage
	}{{senderTx, &evidence.Parent}, {recipientTx, &evidence.Transaction}} {
		if err = read("/api/v3/transactions", url.Values{"hash": {strings.ToLower(item.hash)}, "limit": {"2"}}, nil, item.raw); err != nil {
			return evidence, fmt.Errorf("TON transaction %s: %w", item.hash, err)
		}
		var page struct {
			Transactions []struct {
				Hash    string          `json:"hash"`
				Account string          `json:"account"`
				Now     int64           `json:"now"`
				Block   tonSendBlockRef `json:"block_ref"`
				MCSeqno int64           `json:"mc_block_seqno"`
			} `json:"transactions"`
		}
		if json.Unmarshal(*item.raw, &page) != nil || len(page.Transactions) != 1 {
			return evidence, invalid("missing or ambiguous TON transaction")
		}
		tx := page.Transactions[0]
		raw, e := base64.StdEncoding.DecodeString(tx.Hash)
		if !strings.EqualFold(item.hash, tx.Hash) && (e != nil || !strings.EqualFold(item.hash, hex.EncodeToString(raw))) {
			return evidence, invalid("TON transaction hash differs")
		}
		if item.raw == &evidence.Parent {
			sender, rootHash, dispatchTime = strings.ToLower(tx.Account), tx.Hash, tx.Now
		}
		block, masterSeqno = tx.Block, tx.MCSeqno
	}
	if block.Workchain == nil || *block.Workchain != 0 || block.Seqno <= 0 || masterSeqno <= 0 {
		return evidence, invalid("invalid TON recipient block")
	}
	// Avoid the same shard index as the standard lookup. Select the exact
	// recipient block from the masterchain reference and keep its raw evidence.
	var raw json.RawMessage
	if err = read("/api/v3/masterchainBlockShards", url.Values{"seqno": {strconv.FormatInt(masterSeqno, 10)}}, nil, &raw); err != nil {
		return evidence, fmt.Errorf("TON masterchain block %d: %w", masterSeqno, err)
	}
	var page struct {
		Blocks []json.RawMessage `json:"blocks"`
	}
	if err = json.Unmarshal(raw, &page); err != nil {
		return evidence, err
	}
	var matched []json.RawMessage
	for _, r := range page.Blocks {
		var b tonSendBlockRef
		if err = json.Unmarshal(r, &b); err != nil {
			return evidence, err
		}
		if b.Workchain != nil && *b.Workchain == *block.Workchain && b.Seqno == block.Seqno && b.Shard == block.Shard {
			matched = append(matched, r)
		}
	}
	if len(matched) != 1 {
		return evidence, invalid("missing or ambiguous TON recipient block")
	}
	page.Blocks = matched
	evidence.Block, err = json.Marshal(page)
	if err != nil || recipient == "" {
		return evidence, err
	}
	master, owner, err := allowedTONJetton(n, TONDepositTestMaster, recipient)
	if err != nil {
		return evidence, err
	}
	_, sender, err = allowedTONJetton(n, master, sender)
	if err != nil || dispatchTime <= 0 {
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
	query := url.Values{"account": {sender}, "start_utime": {strconv.FormatInt(dispatchTime-1, 10)}, "end_utime": {strconv.FormatInt(dispatchTime+1, 10)}, "include_actions": {"false"}, "limit": {"2"}}
	if err = read("/api/v3/traces", query, nil, &raw); err != nil {
		return evidence, err
	}
	evidence.Dispatch, evidence.Parent = evidence.Parent, nil
	err = selectJettonTrace(&evidence, rootHash, raw)
	return evidence, err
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
		var tr struct {
			ID           string                     `json:"trace_id"`
			Transactions map[string]json.RawMessage `json:"transactions"`
		}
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
		var dispatch struct {
			Out []struct{ Hash string } `json:"out_msgs"`
		}
		if json.Unmarshal(tr.Transactions[root], &dispatch) != nil || len(dispatch.Out) != 1 || dispatch.Out[0].Hash == "" {
			return invalid("missing Jetton dispatch")
		}
		for _, tx := range tr.Transactions {
			var step struct {
				In struct{ Hash string } `json:"in_msg"`
			}
			if err := json.Unmarshal(tx, &step); err != nil {
				return err
			}
			if step.In.Hash == dispatch.Out[0].Hash {
				if e.Parent != nil {
					return invalid("ambiguous sending Jetton wallet")
				}
				var err error
				e.Parent, err = json.Marshal(map[string][]json.RawMessage{"transactions": {tx}})
				if err != nil {
					return err
				}
			}
		}
	}
	if e.Parent == nil {
		return invalid("missing sending Jetton wallet")
	}
	page.Traces = []json.RawMessage{matched}
	var err error
	e.Trace, err = json.Marshal(page)
	return err
}
