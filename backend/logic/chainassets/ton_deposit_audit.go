package chainassets

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"net/url"
	"strconv"

	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

type TONAuthorizationStatus string

const (
	TONAuthorizationUnknown TONAuthorizationStatus = "unknown"
	TONAuthorizationSeen    TONAuthorizationStatus = "authorization_seen"
	TONAuthorizationUnused  TONAuthorizationStatus = "expired_unused"
	tonAuditPageSize                               = 32
	// Choose a masterchain block beyond the deadline; the actual shard time
	// is checked independently, since a shard can lag the masterchain.
	tonAuditShardMarginSeconds = 60
)

// TONW5Funding accounts for native TON at the payer wallet only.
// A native payment's signed principal is separate from relay funding.
type TONW5Funding struct {
	AttachedNano           string `json:"attachedNano"`
	JettonForwardNano      string `json:"jettonForwardNano"`
	ExecutionFeeNano       string `json:"executionFeeNano"`
	SurplusNano            string `json:"surplusNano"`
	WalletContributionNano string `json:"walletContributionNano"`
}

type TONAuthorizationMatch struct {
	PayerTx            string        `json:"payerTx"`
	RelayAddress       string        `json:"relayAddress"`
	PaymentForwarded   bool          `json:"paymentForwarded"`
	PaymentMessageHash string        `json:"paymentMessageHash,omitempty"`
	W5Funding          *TONW5Funding `json:"w5Funding,omitempty"`
}

type TONAuthorizationAudit struct {
	Status      TONAuthorizationStatus  `json:"status"`
	AuthHash    string                  `json:"authorizationBodyHash"`
	MasterSeqno int64                   `json:"masterchainSeqno"`
	ShardRoot   string                  `json:"shardRoot"`
	ShardTime   uint32                  `json:"shardTime"`
	Complete    bool                    `json:"completeHistory"`
	Checked     int                     `json:"checkedTransactions"`
	Matches     []TONAuthorizationMatch `json:"matches,omitempty"`
}

type tonAuditBlock struct {
	Workchain int    `json:"workchain"`
	Shard     string `json:"shard"`
	Seqno     int64  `json:"seqno"`
	Root      string `json:"root_hash"`
	File      string `json:"file_hash"`
}

func (b tonAuditBlock) valid() bool {
	root, e1 := base64.StdEncoding.DecodeString(b.Root)
	file, e2 := base64.StdEncoding.DecodeString(b.File)
	return b.Seqno > 0 && e1 == nil && e2 == nil && len(root) == 32 && len(file) == 32
}

type tonAuditTxID struct {
	Hash []byte `json:"hash"`
	LT   uint64 `json:"lt,string"`
}

type tonAuditTx struct {
	Data []byte `json:"data"`
}

// AuditTONDepositAuthorization reads a trusted testnet archive for the payer's
// own account, independently of the platform's dispatch and settlement path.
func (s *Service) AuditTONDepositAuthorization(ctx context.Context, q DepositPreview, signature, orderSignature string) (TONAuthorizationAudit, error) {
	relay, err := q.BindTONDeposit(signature, orderSignature)
	if err != nil {
		return TONAuthorizationAudit{Status: TONAuthorizationUnknown}, err
	}
	return s.AuditTONPayerHistory(ctx, relay, q.QuotedAt)
}

// AuditTONPayerHistory follows a relay bound to the user's signed quote.
func (s *Service) AuditTONPayerHistory(ctx context.Context, relay TONDepositRelay, quotedAt int64) (TONAuthorizationAudit, error) {
	result := TONAuthorizationAudit{Status: TONAuthorizationUnknown, AuthHash: relay.AuthHash}
	if relay.validUntil == 0 || quotedAt <= 0 || quotedAt/1000 >= int64(relay.validUntil) {
		return result, invalid("invalid TON authorization window")
	}
	payer, err := address.ParseRawAddr(relay.Sender)
	if err != nil || payer.Workchain() != 0 {
		return result, invalid("expected test W5 basechain payer")
	}
	n, ep, err := s.tonTestnet()
	if err != nil {
		return result, err
	}
	// The caller bounds the full audit. Each archive request also has the configured HTTP timeout.
	read := s.tonReader(ctx, n, ep)
	get := func(method string, query url.Values, dest any) error {
		var raw json.RawMessage
		if err := read("/api/v2/"+method, query, nil, &raw); err != nil {
			return err
		}
		var envelope struct {
			OK     bool
			Result json.RawMessage
		}
		if json.Unmarshal(raw, &envelope) != nil || !envelope.OK || len(envelope.Result) == 0 || string(envelope.Result) == "null" {
			return invalid("missing TON result for " + method)
		}
		return json.Unmarshal(envelope.Result, dest)
	}
	var head struct{ Init, Last tonAuditBlock }
	if err = get("getMasterchainInfo", nil, &head); err != nil {
		return result, err
	}
	if head.Init.Root != TONTestnetZeroState || head.Last.Workchain != -1 || head.Last.Shard != "-9223372036854775808" || !head.Last.valid() {
		return result, invalid("incorrect TON testnet head")
	}
	var master tonAuditBlock
	if err = get("lookupBlock", url.Values{"workchain": {"-1"}, "shard": {head.Last.Shard}, "unixtime": {strconv.FormatInt(int64(relay.validUntil)+tonAuditShardMarginSeconds, 10)}}, &master); err != nil {
		return result, err
	}
	if !master.valid() || master.Workchain != -1 || master.Shard != head.Last.Shard || master.Seqno > head.Last.Seqno || (master.Seqno == head.Last.Seqno && master != head.Last) {
		return result, invalid("incorrect TON audit masterchain block")
	}
	seq := strconv.FormatInt(master.Seqno, 10)
	var list struct{ Shards []tonAuditBlock }
	if err = get("getShards", url.Values{"seqno": {seq}}, &list); err != nil {
		return result, err
	}
	var shard tonAuditBlock
	for _, b := range list.Shards {
		id, err := strconv.ParseInt(b.Shard, 10, 64)
		if err != nil || id == 0 || !b.valid() {
			return result, invalid("invalid TON shard descriptor")
		}
		if b.Workchain == 0 && tlb.ShardID(uint64(id)).ContainsAddress(payer) {
			if shard.Seqno != 0 {
				return result, invalid("ambiguous payer shard")
			}
			shard = b
		}
	}
	if shard.Seqno == 0 {
		return result, invalid("missing TON payer shard")
	}
	var header struct {
		ID       tonAuditBlock
		GlobalID int    `json:"global_id"`
		Time     uint32 `json:"gen_utime"`
		EndLT    uint64 `json:"end_lt,string"`
	}
	if err = get("getBlockHeader", url.Values{"workchain": {"0"}, "shard": {shard.Shard}, "seqno": {strconv.FormatInt(shard.Seqno, 10)}, "root_hash": {shard.Root}, "file_hash": {shard.File}}, &header); err != nil {
		return result, err
	}
	if header.GlobalID != tonTestnetGlobalID || header.ID != shard || header.Time == 0 || header.EndLT == 0 {
		return result, invalid("incorrect payer shard header")
	}
	result.MasterSeqno, result.ShardRoot, result.ShardTime = master.Seqno, shard.Root, header.Time
	if header.Time < relay.validUntil {
		return result, nil
	}
	var snapshot struct {
		Block tonAuditBlock `json:"block_id"`
		Last  tonAuditTxID  `json:"last_transaction_id"`
	}
	if err = get("getAddressInformation", url.Values{"address": {relay.Sender}, "seqno": {seq}}, &snapshot); err != nil {
		return result, err
	}
	if snapshot.Block != master || len(snapshot.Last.Hash) != 32 || snapshot.Last.LT == 0 || snapshot.Last.LT >= header.EndLT {
		return result, invalid("payer snapshot differs from finalized checkpoint")
	}
	latest := header.Time
	next := snapshot.Last
	for next.LT != 0 {
		var history []tonAuditTx
		query := url.Values{"address": {relay.Sender}, "lt": {strconv.FormatUint(next.LT, 10)}, "hash": {base64.StdEncoding.EncodeToString(next.Hash)}, "limit": {strconv.Itoa(tonAuditPageSize)}, "archival": {"true"}}
		if err := get("getTransactions", query, &history); err != nil {
			return result, err
		}
		if len(history) == 0 {
			break
		}
		if err := result.readPage(relay, quotedAt, payer, &next, &latest, history); err != nil {
			return result, err
		}
	}
	return result, nil
}

func (audit *TONAuthorizationAudit) readPage(r TONDepositRelay, quotedAt int64, payer *address.Address, next *tonAuditTxID, latest *uint32, history []tonAuditTx) error {
	if len(history) > tonAuditPageSize {
		return invalid("unexpected TON account history size")
	}
	for i, row := range history {
		roots, err := cell.FromBOCMultiRoot(row.Data)
		if err != nil || len(roots) != 1 || roots[0].GetType() != cell.OrdinaryCellType || !bytes.Equal(roots[0].Hash(), next.Hash) {
			return invalid("TON history does not match account transaction hash")
		}
		var tx tlb.Transaction
		if err = tlb.LoadFromCell(&tx, roots[0].BeginParse()); err != nil {
			return err
		}
		if !bytes.Equal(tx.AccountAddr, payer.Data()) || tx.LT != next.LT || tx.PrevTxLT >= tx.LT || tx.Now == 0 || tx.Now > *latest {
			return invalid("inconsistent TON payer transaction history")
		}
		audit.Checked++
		match, err := tonAuthorizationMatch(r, payer, &tx, next.Hash)
		if err != nil {
			return err
		}
		if match != nil {
			audit.Status = TONAuthorizationSeen
			audit.Matches = append(audit.Matches, *match)
		}
		if tx.PrevTxLT == 0 {
			if !bytes.Equal(tx.PrevTxHash, make([]byte, 32)) || i != len(history)-1 {
				return invalid("inconsistent beginning of TON account history")
			}
			// A later recreation of the address cannot rule out an earlier
			// lifetime during which this order was valid.
			audit.Complete = tx.OrigStatus == tlb.AccountStatusNonExist && int64(tx.Now) < quotedAt/1000
			if len(audit.Matches) == 0 && audit.Complete {
				audit.Status = TONAuthorizationUnused
			}
			next.LT = 0
			break
		}
		*latest = tx.Now
		*next = tonAuditTxID{tx.PrevTxHash, tx.PrevTxLT}
	}
	return nil
}

func tonAuthorizationMatch(r TONDepositRelay, payer *address.Address, tx *tlb.Transaction, hash []byte) (*TONAuthorizationMatch, error) {
	if tx.IO.In == nil || tx.IO.In.MsgType != tlb.MsgTypeInternal {
		return nil, nil
	}
	msg := tx.IO.In.AsInternal()
	if msg.Body == nil || hex.EncodeToString(msg.Body.Hash()) != r.AuthHash {
		return nil, nil
	}
	if msg.DstAddr == nil || !msg.DstAddr.Equals(payer) || msg.SrcAddr == nil || msg.SrcAddr.Type() != address.StdAddress {
		return nil, invalid("incorrect TON authorization envelope")
	}
	match := &TONAuthorizationMatch{PayerTx: hex.EncodeToString(hash), RelayAddress: msg.SrcAddr.StringRaw()}
	if err := match.readForwardedPayment(r, tx); err != nil {
		return nil, err
	}
	return match, nil
}

func (m *TONAuthorizationMatch) readForwardedPayment(r TONDepositRelay, tx *tlb.Transaction) error {
	if tx.Now >= r.validUntil || tx.IO.In.AsInternal().Bounced || tx.IO.Out == nil || tx.OutMsgCount != 1 {
		return nil
	}
	// Keep the original wire cell: re-encoding a decoded message can choose a
	// different inline/reference layout and change its hash.
	entries, err := tx.IO.Out.List.LoadAll()
	if err != nil {
		return err
	}
	if len(entries) != 1 {
		return errors.New("unexpected W5 authorization output count")
	}
	wire, err := entries[0].Value.LoadRefCell()
	if err != nil {
		return err
	}
	var out tlb.Message
	if err = out.LoadFromCell(wire.BeginParse()); err != nil {
		return err
	}
	if out.MsgType != tlb.MsgTypeInternal {
		return errors.New("unexpected W5 authorization output")
	}
	msg := out.AsInternal()
	if msg.SrcAddr == nil || msg.SrcAddr.StringRaw() != r.Sender || msg.DstAddr == nil || msg.Body == nil || msg.Bounced || !msg.IHRDisabled || msg.StateInit != nil || (msg.ExtraCurrencies != nil && !msg.ExtraCurrencies.IsEmpty()) {
		return nil
	}
	jettonForward := new(big.Int)
	if j := r.Jetton; j != nil {
		if !msg.Bounce || msg.DstAddr.StringRaw() != j.SenderWallet || msg.Amount.Nano().Cmp(big.NewInt(TONJettonTransferNano)) != 0 || hex.EncodeToString(msg.Body.Hash()) != j.PaymentHash {
			return nil
		}
		jettonForward = msg.Amount.Nano()
	} else if msg.Bounce || msg.DstAddr.StringRaw() != r.Recipient || msg.Amount.Nano().Cmp(r.Atoms) != 0 || msg.Body.BitsSize() != 0 || msg.Body.RefsNum() != 0 {
		return nil
	}
	m.PaymentForwarded = true
	m.PaymentMessageHash = hex.EncodeToString(wire.Hash())
	attached := tx.IO.In.AsInternal().Amount.Nano()
	// TotalFees already includes the collected part of this message's forwarding fee.
	fee := new(big.Int).Add(tx.TotalFees.Coins.Nano(), msg.FwdFee.Nano())
	surplus := new(big.Int).Sub(attached, jettonForward)
	surplus.Sub(surplus, fee)
	contribution := new(big.Int)
	if surplus.Sign() < 0 {
		contribution.Neg(surplus)
		surplus.SetInt64(0)
	}
	m.W5Funding = &TONW5Funding{
		AttachedNano: attached.String(), JettonForwardNano: jettonForward.String(),
		ExecutionFeeNano: fee.String(), SurplusNano: surplus.String(), WalletContributionNano: contribution.String(),
	}
	return nil
}
