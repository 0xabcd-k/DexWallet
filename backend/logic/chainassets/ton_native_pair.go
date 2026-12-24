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
	return evidence, err
}
