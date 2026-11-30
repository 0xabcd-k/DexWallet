package chainassets

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
)

// TONJettonWalletHistory contains the intervening account transactions and a
// serialized opening token balance. The verifier binds both to the original trace.
type TONJettonWalletHistory struct {
	Transactions []json.RawMessage `json:"transactions"`
	InitialData  string            `json:"initialData"`
}

func (s *Service) ReadTONJettonWalletHistory(ctx context.Context, wallet string, first, last uint64, mcBefore int64) (*TONJettonWalletHistory, error) {
	n, endpoint, err := s.tonTestnet()
	if err != nil {
		return nil, err
	}
	account, err := normalizeAddress(n, wallet)
	if err != nil || last <= first || last-first < 2 || mcBefore < 1 {
		return nil, invalid("invalid Jetton refund history range")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	read := s.tonReader(ctx, n, endpoint)
	q := url.Values{"account": {account}, "start_lt": {strconv.FormatUint(first+1, 10)}, "end_lt": {strconv.FormatUint(last-1, 10)}, "limit": {"1000"}, "sort": {"asc"}}
	var raw json.RawMessage
	if err = read("/api/v3/transactions", q, nil, &raw); err != nil {
		return nil, err
	}
	var h TONJettonWalletHistory
	if json.Unmarshal(raw, &h) != nil || h.Transactions == nil {
		return nil, invalid("missing Jetton account history")
	}
	if len(h.Transactions) == 0 {
		return &h, nil
	}
	if err = read("/api/v2/getAddressInformation", url.Values{"address": {account}, "seqno": {strconv.FormatInt(mcBefore, 10)}}, nil, &raw); err != nil {
		return nil, err
	}
	var snapshot struct {
		OK     bool
		Result struct{ State, Data string }
	}
	if json.Unmarshal(raw, &snapshot) != nil || !snapshot.OK || snapshot.Result.State != "active" || snapshot.Result.Data == "" {
		return nil, invalid("missing historical Jetton wallet data")
	}
	h.InitialData = snapshot.Result.Data
	return &h, nil
}
