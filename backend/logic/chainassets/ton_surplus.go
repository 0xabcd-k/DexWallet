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
	"time"
)

// TONSurplusLookup is derived from the verified, persisted platform signature.
// The caller never supplies transaction hashes for scheduled recovery.
type TONSurplusLookup struct {
	Sender, Recipient, AssetID, BodyHash string
	ValidUntil                           uint32
}

type tonAccountTrace struct {
	ID           string                     `json:"trace_id"`
	Transactions map[string]json.RawMessage `json:"transactions"`
	Incomplete   *bool                      `json:"is_incomplete"`
	Info         struct {
		State   string `json:"trace_state"`
		Pending *int   `json:"pending_messages"`
		Count   int    `json:"transactions"`
	} `json:"trace_info"`
}

type tonAccountStep struct {
	Account string `json:"account"`
	Hash    string `json:"hash"`
	Now     int64  `json:"now"`
	In      struct {
		Source  string `json:"source"`
		Hash    string `json:"hash"`
		Content struct {
			Hash string `json:"hash"`
		} `json:"message_content"`
	} `json:"in_msg"`
	Out []struct {
		Hash string `json:"hash"`
	} `json:"out_msgs"`
	Block   tonSendBlockRef `json:"block_ref"`
	MCSeqno int64           `json:"mc_block_seqno"`
}

// Only follow a single outgoing message to its unique consumer. Neither map
// iteration order nor token notifications establish delivery.
func (tr tonAccountTrace) child(parent string) (string, error) {
	var tx tonAccountStep
	if json.Unmarshal(tr.Transactions[parent], &tx) != nil || len(tx.Out) != 1 || tx.Out[0].Hash == "" {
		return "", invalid("expected one outgoing TON message")
	}
	var found string
	for h, raw := range tr.Transactions {
		var step tonAccountStep
		if err := json.Unmarshal(raw, &step); err != nil {
			return "", err
		}
		if step.In.Hash != tx.Out[0].Hash {
			continue
		}
		if found != "" || h == "" || step.Hash != h || h == parent {
			return "", invalid("ambiguous TON message destination")
		}
		found = h
	}
	if found == "" {
		return "", invalid("missing TON message destination")
	}
	return found, nil
}

// Keep each trace response below the shared RPC body limit. Scan subsequent
// pages within the observation timeout before accepting a unique match.
const tonSurplusTracePageSize = 16

type tonReadFunc func(string, url.Values, any, *json.RawMessage) error

// ReadTONSurplusEvidence bypasses the message and trace-by-hash indexes. The
// signature expires five minutes after the simulation's chain head. A missing
// result never proves failure, even after expiry.
func (s *Service) ReadTONSurplusEvidence(ctx context.Context, q TONSurplusLookup) (TONEvidence, error) {
	var out TONEvidence
	n, ep, err := s.tonTestnet()
	if err != nil {
		return out, err
	}
	sender, err := normalizeAddress(n, q.Sender)
	if err != nil {
		return out, err
	}
	body, err := hex.DecodeString(q.BodyHash)
	end := int64(q.ValidUntil)
	start := end - int64(tonRelayValidity/time.Second)
	if err != nil || len(body) != 32 || start <= 0 || !IsTONWithdrawalAsset(q.AssetID) {
		return out, invalid("invalid TON surplus lookup")
	}
	jetton := q.AssetID == TONDepositTestUSDT
	var master, recipient string
	if jetton {
		master, recipient, err = allowedTONJetton(n, TONDepositTestMaster, q.Recipient)
		if err != nil {
			return out, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	read := s.tonReader(ctx, n, ep)
	if err = read("/api/v2/getMasterchainInfo", nil, nil, &out.Masterchain); err != nil {
		return out, err
	}
	if err = checkTONTestnet(out.Masterchain); err != nil {
		return out, err
	}
	trace, raw, err := findTONSurplusTrace(read, sender, base64.StdEncoding.EncodeToString(body), start, end)
	if err != nil {
		return out, err
	}
	if raw == nil {
		out.Parent = json.RawMessage(`{"transactions":[]}`)
		return out, nil
	}
	step, err := trace.readSurplusPages(read, &out, raw, jetton)
	if err != nil {
		return TONEvidence{}, err
	}
	out.Block, err = readTONMasterShard(read, step.Block, step.MCSeqno)
	if err != nil || !jetton {
		return out, err
	}
	if err = read("/api/v3/runGetMethod", nil, tonWalletQuery(master, sender), &out.SenderWallet); err != nil {
		return out, err
	}
	if len(out.Transaction) != 0 {
		err = read("/api/v3/runGetMethod", nil, tonWalletQuery(master, recipient), &out.Wallet)
	}
	return out, err
}

func findTONSurplusTrace(read tonReadFunc, sender, body string, start, end int64) (tonAccountTrace, json.RawMessage, error) {
	query := url.Values{
		"account": {sender}, "start_utime": {strconv.FormatInt(start, 10)}, "end_utime": {strconv.FormatInt(end, 10)},
		"include_actions": {"false"}, "limit": {strconv.Itoa(tonSurplusTracePageSize)}, "sort": {"asc"},
	}
	var match tonAccountTrace
	var selected json.RawMessage
	var previousLast string
	for offset := 0; ; offset += tonSurplusTracePageSize {
		query.Set("offset", strconv.Itoa(offset))
		var raw json.RawMessage
		if err := read("/api/v3/traces", query, nil, &raw); err != nil {
			return match, nil, fmt.Errorf("TON surplus account traces: %w", err)
		}
		var page struct {
			Traces []json.RawMessage `json:"traces"`
		}
		if json.Unmarshal(raw, &page) != nil || page.Traces == nil || len(page.Traces) > tonSurplusTracePageSize {
			return match, nil, invalid("invalid TON surplus trace page")
		}
		var item tonAccountTrace
		for _, candidate := range page.Traces {
			item = tonAccountTrace{}
			var root tonAccountStep
			if json.Unmarshal(candidate, &item) != nil || item.ID == "" || json.Unmarshal(item.Transactions[item.ID], &root) != nil {
				return match, nil, invalid("missing TON trace root")
			}
			if !strings.EqualFold(root.Account, sender) || root.In.Source != "" || root.In.Content.Hash != body {
				continue
			}
			if root.Hash != item.ID || root.Now < start || root.Now >= end || selected != nil {
				return match, nil, invalid("inconsistent or ambiguous TON surplus dispatch")
			}
			match, selected = item, candidate
		}
		if len(page.Traces) < tonSurplusTracePageSize {
			return match, selected, nil
		}
		if item.ID == previousLast {
			return match, nil, invalid("TON surplus trace page did not advance")
		}
		previousLast = item.ID
	}
}

// The final step to verify can be a credit, a bounce or the original wallet
// transaction alone if the wallet skipped the transfer.
func (tr tonAccountTrace) readSurplusPages(read tonReadFunc, out *TONEvidence, matched json.RawMessage, jetton bool) (tonAccountStep, error) {
	var last tonAccountStep
	if tr.Incomplete == nil || *tr.Incomplete || tr.Info.State != "complete" || tr.Info.Pending == nil || *tr.Info.Pending != 0 {
		return last, fmt.Errorf("TON surplus trace %s still pending", tr.ID)
	}
	if len(tr.Transactions) != tr.Info.Count || (!jetton && tr.Info.Count > 2) {
		return last, invalid("inconsistent TON surplus transaction count")
	}
	pages := []*json.RawMessage{&out.Parent, &out.Transaction}
	if jetton {
		pages = []*json.RawMessage{&out.Dispatch, &out.Parent, &out.Transaction}
	}
	if tr.Info.Count == 1 {
		pages = pages[:1]
	}
	h := tr.ID
	var err error
	for i, page := range pages {
		if i > 0 {
			h, err = tr.child(h)
			if err != nil {
				return last, err
			}
		}
		last, err = readTONTransaction(read, h, page)
		if err != nil {
			return last, err
		}
	}
	if jetton && tr.Info.Count > 1 {
		out.Trace, err = json.Marshal(map[string][]json.RawMessage{"traces": {matched}})
	}
	return last, err
}
