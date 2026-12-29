package chainreceipt

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/go-sql-driver/mysql"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	SingleUseAddress       = "single_use"
	TONMemo                = "ton_memo"
	ReceiveDeposit         = "deposit"
	ReceiveMerchantPayment = "merchant_payment"
)

var (
	ErrReceiveAddressExhausted = errors.New("no unused single-use collection address on this network")
	ErrNoReceiveRequest        = errors.New("no issued request matches this receipt")
	ErrReceiveMismatch         = errors.New("receipt differs from issued payment terms")
	ErrReceiveWindow           = errors.New("receipt outside issued collection window")
	ErrReceiveConflict         = errors.New("collection address, request or event already assigned differently")
	receiveKey                 = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
)

// TreasuryMovePrefix marks internal transfers between platform wallets, including
// addresses which have never been registered for customer collections.
const TreasuryMovePrefix = "treasury-move:"

type ReceiveTerms struct {
	Key           string `json:"key"`
	Network       string `json:"network"`
	AssetID       string `json:"assetId"`
	Payer         string `json:"payer"`
	Recipient     string `json:"recipient"`
	Atoms         string `json:"atoms"`
	Purpose       string `json:"purpose"`
	BeneficiaryID int64  `json:"beneficiaryId"`
	ExpiresAt     int64  `json:"expiresAt"`
}

type EventKey struct {
	Network   string `json:"network"`
	Signature string `json:"signature"`
	Kind      string `json:"kind"`
	Index     int    `json:"index"`
}

type ReceiveRequest struct {
	ReceiveTerms
	Route       string    `json:"route"`
	Reference   string    `json:"reference,omitempty"`
	OpensAt     int64     `json:"opensAt"`
	Event       *EventKey `json:"event,omitempty"`
	ExcessAtoms string    `json:"excessAtoms,omitempty"`
	Supplement  *EventKey `json:"supplement,omitempty"`
}

type Attribution struct {
	conn         sqlx.SqlConn
	networks     []chainassets.Network
	addresses    model.ChainReceiveAddressModel
	requests     model.ChainReceiveRequestModel
	events       model.ChainTransferEventModel
	observations model.ChainObservedTransactionModel
}

func NewAttribution(conn sqlx.SqlConn, networks []chainassets.Network) *Attribution {
	return &Attribution{
		conn: conn, networks: networks,
		addresses:    model.NewChainReceiveAddressModel(conn),
		requests:     model.NewChainReceiveRequestModel(conn),
		events:       model.NewChainTransferEventModel(conn),
		observations: model.NewChainObservedTransactionModel(conn),
	}
}

func receiveOwner(network, raw string) (string, error) {
	switch network {
	case chainassets.TONTestnet:
		owner, err := tonAddress(network, raw)
		if err == nil && !strings.HasSuffix(owner, ":"+strings.Repeat("0", 64)) {
			return owner, nil
		}
	case chainassets.BaseSepolia:
		owner, err := chainassets.NormalizeBaseAddress(raw)
		if err == nil && owner != zeroEVMAddress {
			return owner, nil
		}
	case chainassets.SolanaDevnet:
		if key(raw, 32) && raw != SystemProgram {
			return raw, nil
		}
	case chainassets.TRONNile:
		if tronUserAddress(raw) {
			return raw, nil
		}
	}
	return "", ErrInvalidRequest
}

func validReceiveAtoms(network, asset, amount string) bool {
	switch network {
	case chainassets.SolanaDevnet:
		return atoms(amount)
	case chainassets.TONTestnet:
		_, err := tonNumber(amount, 120, true)
		return err == nil
	case chainassets.TRONNile:
		if asset == chainassets.TRONNile+":trx" {
			n, err := strconv.ParseInt(amount, 10, 64)
			return err == nil && n > 0 && strconv.FormatInt(n, 10) == amount
		}
	}
	return decimal256(amount)
}

func (a *Attribution) enabled(network, assetID string) bool {
	for _, n := range a.networks {
		if n.ID == network && n.Testnet && n.Enabled {
			return assetID == "" || slices.ContainsFunc(n.Assets, func(v chainassets.Asset) bool { return v.ID == assetID })
		}
	}
	return false
}

func receiveDuplicate(err error) bool {
	var e *mysql.MySQLError
	return errors.As(err, &e) && e.Number == 1062
}

// Register is for the operator's independently verified platform-owned inventory.
// A single-use address must be fresh and held permanently for the issued request.
func (a *Attribution) Register(ctx context.Context, network, owner, route string) error {
	owner, err := receiveOwner(network, owner)
	if err != nil || !a.enabled(network, "") || (route != SingleUseAddress && !(route == TONMemo && network == chainassets.TONTestnet)) {
		return ErrInvalidRequest
	}
	_, err = registerOwner(ctx, a.addresses, network, owner, route)
	return err
}

func registerOwner(ctx context.Context, addresses model.ChainReceiveAddressModel, network, owner, route string) (bool, error) {
	_, err := addresses.Insert(ctx, &model.ChainReceiveAddress{Network: network, Owner: owner, Route: route})
	if !receiveDuplicate(err) {
		return err == nil, err
	}
	existing, err := addresses.RegisteredRoute(ctx, network, owner)
	if err == nil && existing != route {
		return false, fmt.Errorf("%w: %s owner %s registered for %s", ErrReceiveConflict, network, owner, existing)
	}
	return false, err
}

func (a *Attribution) Find(ctx context.Context, requestKey string) (ReceiveRequest, error) {
	if !receiveKey.MatchString(requestKey) {
		return ReceiveRequest{}, ErrInvalidRequest
	}
	row, err := a.requests.FindOneByRequestKey(ctx, requestKey)
	if err != nil {
		return ReceiveRequest{}, err
	}
	addr, err := a.addresses.FindOne(ctx, row.AddressId)
	if err != nil {
		return ReceiveRequest{}, err
	}
	out := ReceiveRequest{
		ReceiveTerms: ReceiveTerms{
			Key: row.RequestKey, Network: addr.Network, AssetID: row.AssetId,
			Payer: row.PayerOwner, Recipient: addr.Owner, Atoms: row.AmountAtoms,
			Purpose: row.Purpose, BeneficiaryID: row.BeneficiaryId, ExpiresAt: row.ExpiresAt,
		},
		Route: addr.Route, Reference: row.PaymentReference, OpensAt: row.OpensAt,
	}
	if row.MatchedEventId.Valid {
		ev, err := a.events.FindOne(ctx, row.MatchedEventId.Int64)
		if err != nil {
			return ReceiveRequest{}, err
		}
		tx, err := a.observations.FindOne(ctx, ev.TransactionId)
		if err != nil {
			return ReceiveRequest{}, err
		}
		if ev.AmountAtoms != row.AmountAtoms {
			if (addr.Network == chainassets.SolanaDevnet || addr.Network == chainassets.BaseSepolia || addr.Network == chainassets.TONTestnet) && row.Purpose == ReceiveMerchantPayment && lessAtoms(ev.AmountAtoms, row.AmountAtoms) {
				out.Supplement, err = a.confirmedSupplement(ctx, row, ev, tx, addr)
			} else {
				out.ExcessAtoms, err = MerchantExcess(row, ev.AmountAtoms)
			}
			if err != nil {
				return ReceiveRequest{}, err
			}
		}
		out.Event = &EventKey{Network: tx.Network, Signature: tx.Signature, Kind: ev.EventKind, Index: int(ev.InstructionIndex)}
	}
	return out, nil
}

// Open freezes the terms before the destination is returned to the wallet.
// An omitted recipient allocates a registered single-use address on this network.
func (a *Attribution) Open(ctx context.Context, terms ReceiveTerms) (ReceiveRequest, error) {
	var empty ReceiveRequest
	if !receiveKey.MatchString(terms.Key) || terms.BeneficiaryID <= 0 || (terms.Purpose != ReceiveDeposit && terms.Purpose != ReceiveMerchantPayment) || !validReceiveAtoms(terms.Network, terms.AssetID, terms.Atoms) || terms.ExpiresAt <= 0 {
		return empty, ErrInvalidRequest
	}
	var err error
	if terms.Recipient != "" {
		terms.Recipient, err = receiveOwner(terms.Network, terms.Recipient)
		if err != nil {
			return empty, ErrInvalidRequest
		}
	}
	terms.Payer, err = receiveOwner(terms.Network, terms.Payer)
	if err != nil || terms.Payer == terms.Recipient {
		return empty, ErrInvalidRequest
	}
	if old, err := a.existingRequest(ctx, terms); !errors.Is(err, model.ErrNotFound) {
		return old, err
	}
	if terms.AssetID == "" || !a.enabled(terms.Network, terms.AssetID) {
		return empty, ErrInvalidRequest
	}
	if err = a.checkReceivePayer(ctx, terms); err != nil {
		return empty, err
	}

	for {
		id, ref, err := a.receiveTarget(ctx, terms)
		if err == nil {
			err = a.issueRequest(ctx, terms, id, ref)
		}
		if err == nil {
			return a.existingRequest(ctx, terms)
		}
		// A concurrent writer can win either unique key between selection and
		// insertion, or take the last address before our availability query.
		duplicate := receiveDuplicate(err)
		if !duplicate && !errors.Is(err, ErrReceiveAddressExhausted) && !errors.Is(err, ErrReceiveWindow) && !errors.Is(err, ErrInvalidRequest) {
			return empty, err
		}
		if found, lookupErr := a.existingRequest(ctx, terms); !errors.Is(lookupErr, model.ErrNotFound) {
			return found, lookupErr
		}
		if !duplicate {
			return empty, err
		}
		if terms.Recipient != "" {
			return empty, ErrReceiveConflict
		}
		// Another request claimed this address. Read the current inventory again.
	}
}

func (a *Attribution) checkReceivePayer(ctx context.Context, terms ReceiveTerms) error {
	_, err := a.addresses.FindOneByNetworkOwner(ctx, terms.Network, terms.Payer)
	switch {
	case errors.Is(err, model.ErrNotFound):
		return nil
	case err != nil:
		return err
	default:
		return fmt.Errorf("%w: platform source", ErrInvalidRequest)
	}
}

func (a *Attribution) existingRequest(ctx context.Context, terms ReceiveTerms) (ReceiveRequest, error) {
	found, err := a.Find(ctx, terms.Key)
	if err != nil {
		return ReceiveRequest{}, err
	}
	if terms.Recipient == "" {
		if found.Route != SingleUseAddress {
			return ReceiveRequest{}, ErrReceiveConflict
		}
		terms.Recipient = found.Recipient
	}
	if found.ReceiveTerms != terms {
		return ReceiveRequest{}, ErrReceiveConflict
	}
	return found, nil
}

func (a *Attribution) receiveTarget(ctx context.Context, t ReceiveTerms) (int64, string, error) {
	if t.Recipient == "" {
		var choice struct {
			AddressID    sql.NullInt64 `db:"address_id"`
			WithinWindow bool          `db:"within_window"`
		}
		err := a.conn.QueryRowCtx(ctx, &choice, `SELECT UNIX_TIMESTAMP()+1<? AS within_window, (
			SELECT a.id FROM chain_receive_address a
			WHERE a.network=? AND a.route=? AND a.owner<>? AND NOT EXISTS (
				SELECT 1 FROM chain_receive_request r WHERE r.address_id=a.id
			) ORDER BY a.id LIMIT 1
		) AS address_id`, t.ExpiresAt, t.Network, SingleUseAddress, t.Payer)
		if err != nil {
			return 0, "", err
		}
		if !choice.WithinWindow {
			return 0, "", ErrReceiveWindow
		}
		if !choice.AddressID.Valid {
			return 0, "", fmt.Errorf("%w: %s", ErrReceiveAddressExhausted, t.Network)
		}
		return choice.AddressID.Int64, "", nil
	}
	addr, err := a.addresses.FindOneByNetworkOwner(ctx, t.Network, t.Recipient)
	if err != nil {
		return 0, "", fmt.Errorf("registered platform address required: %w", err)
	}
	if addr.Route != TONMemo {
		return addr.Id, "", nil
	}
	var token [16]byte
	if _, err = rand.Read(token[:]); err != nil {
		return 0, "", err
	}
	return addr.Id, receiveMemoPrefix + hex.EncodeToString(token[:]), nil
}

func (a *Attribution) issueRequest(ctx context.Context, terms ReceiveTerms, id int64, ref string) error {
	// Address selection is advisory. This insert claims both the attempt key
	// and (address_id, payment_reference) atomically, with database-clock expiry.
	res, err := a.conn.ExecCtx(ctx, `INSERT INTO chain_receive_request
		(request_key,address_id,payment_reference,purpose,beneficiary_id,payer_owner,asset_id,amount_atoms,opens_at,expires_at)
		SELECT ?,?,?,?,?,?,?,?,UNIX_TIMESTAMP()+1,? WHERE UNIX_TIMESTAMP()+1<? AND NOT EXISTS
		(SELECT 1 FROM chain_receive_address WHERE network=? AND owner=?)`, terms.Key, id, ref, terms.Purpose, terms.BeneficiaryID, terms.Payer, terms.AssetID, terms.Atoms, terms.ExpiresAt, terms.ExpiresAt, terms.Network, terms.Payer)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		if err = a.checkReceivePayer(ctx, terms); err != nil {
			return err
		}
		return ErrReceiveWindow
	}
	return err
}

func (k EventKey) normalized() (EventKey, error) {
	if k.Index < 0 || k.Index > math.MaxInt32 {
		return k, ErrInvalidRequest
	}
	switch k.Network {
	case chainassets.SolanaDevnet:
		if k.Kind == SolanaInstruction && key(k.Signature, 64) {
			return k, nil
		}
	case chainassets.BaseSepolia:
		if hexData(k.Signature, 32) && ((k.Kind == EVMValue && k.Index == 0) || k.Kind == EVMLog || (k.Kind == EVMCall && k.Index > 0)) {
			k.Signature = strings.ToLower(k.Signature)
			return k, nil
		}
	case chainassets.TRONNile:
		if tronHex(k.Signature, 32) && ((k.Kind == TRONTransfer && k.Index == 0) || k.Kind == TRONLog) {
			k.Signature = strings.ToLower(k.Signature)
			return k, nil
		}
	case chainassets.TONTestnet:
		h, err := tonHash(k.Signature)
		if err == nil && k.Index == 0 && (k.Kind == TONIncoming || k.Kind == TONJetton) {
			k.Signature = h
			return k, nil
		}
	}
	return k, ErrInvalidRequest
}

// Match accepts only the location of a previously verified event. The stored owner and
// the event's own message determine the request. The caller cannot select a beneficiary.
func (a *Attribution) Match(ctx context.Context, hint EventKey) (ReceiveRequest, error) {
	return a.match(ctx, hint, 0, false)
}

// MatchExpected requires the independently resolved request to match the one
// reviewed by the operator, including on shared addresses. Check it before
// writing so a stale or incorrect reference can never select another request.
func (a *Attribution) MatchExpected(ctx context.Context, hint EventKey, requestID int64) (ReceiveRequest, error) {
	if requestID <= 0 {
		return ReceiveRequest{}, ErrInvalidRequest
	}
	return a.match(ctx, hint, requestID, false)
}

// MerchantExcess splits canonical original-asset units without a decimal
// precision limit. Both the preview and the binding use the frozen terms.
func MerchantExcess(row *model.ChainReceiveRequest, received string) (string, error) {
	actual, ok := new(big.Int).SetString(received, 10)
	expected, valid := new(big.Int).SetString(row.AmountAtoms, 10)
	if row.Purpose != ReceiveMerchantPayment || !ok || !valid || expected.Sign() <= 0 || actual.Cmp(expected) <= 0 {
		return "", ErrReceiveMismatch
	}
	return actual.Sub(actual, expected).String(), nil
}

// AllocateMerchantExcess runs inside the review transaction holding the
// original request and transfer locks. The operator supplies no amounts.
func AllocateMerchantExcess(ctx context.Context, tx sqlx.Session, hint EventKey, requestID int64) (ReceiveRequest, error) {
	if requestID <= 0 {
		return ReceiveRequest{}, ErrInvalidRequest
	}
	a := NewAttribution(sqlx.NewSqlConnFromSession(tx), nil)
	return a.match(ctx, hint, requestID, true)
}

func (a *Attribution) match(ctx context.Context, hint EventKey, expectedID int64, allocate bool) (ReceiveRequest, error) {
	var empty ReceiveRequest
	k, err := hint.normalized()
	if err != nil {
		return empty, err
	}
	tx, err := a.observations.FindOneByNetworkSignature(ctx, k.Network, k.Signature)
	if err != nil {
		return empty, err
	}
	ev, err := a.events.FindOneByTransactionIdEventKindInstructionIndex(ctx, tx.Id, k.Kind, int64(k.Index))
	if err != nil {
		return empty, err
	}
	// The merchant reference reserves this transfer even before operator review.
	if k.Network == chainassets.TONTestnet && (k.Kind == TONIncoming || k.Kind == TONJetton && ev.AssetId == chainassets.TONDepositTestUSDT) {
		var proof chainassets.TONEvidence
		if err = json.Unmarshal([]byte(tx.EvidenceJson), &proof); err != nil {
			return empty, err
		}
		ref, e := tonReturnReference(k.Kind, proof)
		if e != nil {
			return empty, e
		}
		if ref != nil {
			return empty, ErrReceiveConflict
		}
	}
	if k.Network == chainassets.SolanaDevnet && combinedReturnAsset(ev.AssetId) {
		_, ref, e := combinedMemo([]byte(tx.EvidenceJson))
		if e != nil {
			return empty, e
		}
		if ref != nil {
			origin, q, e := combinedOrigin(ctx, a.conn, ref, ev.RecipientOwner, false)
			if e != nil {
				return empty, e
			}
			if origin != nil && ev.AssetId == q.AssetID {
				return empty, ErrReceiveConflict
			}
		}
	}
	addr, err := a.addresses.FindOneByNetworkOwner(ctx, k.Network, ev.RecipientOwner)
	if errors.Is(err, model.ErrNotFound) {
		return empty, ErrNoReceiveRequest
	}
	if err != nil {
		return empty, err
	}
	when, ref, err := ReceiveEvidence(k, tx.EvidenceJson, addr.Route)
	if err != nil {
		return empty, err
	}
	row, err := a.requests.FindOneByAddressIdPaymentReference(ctx, addr.Id, ref)
	if errors.Is(err, model.ErrNotFound) {
		return empty, ErrNoReceiveRequest
	}
	if err != nil {
		return empty, err
	}
	if expectedID != 0 && row.Id != expectedID {
		return empty, ErrReceiveConflict
	}
	if row.PayerOwner != ev.SourceOwner || row.AssetId != ev.AssetId {
		return empty, ErrReceiveMismatch
	}
	if allocate {
		if row.MatchedEventId.Valid {
			return empty, ErrReceiveConflict
		}
		if _, err = MerchantExcess(row, ev.AmountAtoms); err != nil {
			return empty, err
		}
	} else if row.AmountAtoms != ev.AmountAtoms {
		return empty, ErrReceiveMismatch
	}
	if when < row.OpensAt || when >= row.ExpiresAt {
		return empty, ErrReceiveWindow
	}
	if k.Network == chainassets.SolanaDevnet && combinedReturnAsset(ev.AssetId) && tx.FeePayer == ev.SourceOwner {
		var version int
		if err := a.conn.QueryRowCtx(ctx, &version, "SELECT version FROM schema_migrations_business WHERE dirty=0"); err != nil {
			return empty, err
		}
		if version >= combinedReturnVersion {
			var refund bool
			query := "SELECT EXISTS(SELECT 1 FROM solana_payout p JOIN merchant_combined_sol_return r ON r.payout_id=p.id WHERE p.signature=?)"
			if version >= 89 {
				query = "SELECT EXISTS(SELECT 1 FROM solana_payout p JOIN merchant_sol_return_attempt a ON a.payout_id=p.id WHERE p.signature=?)"
			}
			args := []any{k.Signature}
			if version >= 150 {
				query += " OR EXISTS(SELECT 1 FROM solana_payout WHERE signature=? AND request_key LIKE ?)"
				args = append(args, k.Signature, TreasuryMovePrefix+"%")
			}
			if err := a.conn.QueryRowCtx(ctx, &refund, query, args...); err != nil {
				return empty, err
			}
			if refund {
				return empty, ErrReceiveConflict
			}
		}
	}
	if k.Network == chainassets.SolanaDevnet && k.Kind == SolanaInstruction && tx.FeePayer != ev.SourceOwner {
		if err := a.checkSolDepositReservation(ctx, k.Signature); err != nil {
			return empty, err
		}
	}
	if k.Network == chainassets.BaseSepolia && k.Kind == EVMCall && ev.AssetId == chainassets.BaseSepoliaETH && strings.EqualFold(tx.FeePayer, ev.RecipientOwner) {
		// The fixed ETH permission allows only the sponsor to redeem. Its exact hash
		// is written before broadcast, including when the send response is lost.
		var version int
		if err := a.conn.QueryRowCtx(ctx, &version, "SELECT version FROM schema_migrations_business WHERE dirty=0"); err != nil {
			return empty, err
		}
		if version >= 44 {
			var reserved bool
			if err := a.conn.QueryRowCtx(ctx, &reserved, "SELECT EXISTS(SELECT 1 FROM base_deposit_order WHERE tx_hash=? AND asset_id=?)", k.Signature, chainassets.BaseSepoliaETH); err != nil {
				return empty, err
			}
			if reserved {
				return empty, ErrReceiveConflict
			}
		}
	}
	if k.Network == chainassets.BaseSepolia && k.Kind == EVMValue && ev.AssetId == chainassets.BaseSepoliaETH {
		var version int
		if err := a.conn.QueryRowCtx(ctx, &version, "SELECT version FROM schema_migrations_business WHERE dirty=0"); err != nil {
			return empty, err
		}
		if version >= combinedBaseReturnVersion {
			var separate bool
			if err := a.conn.QueryRowCtx(ctx, &separate, "SELECT EXISTS(SELECT 1 FROM merchant_combined_base_return WHERE event_id=?)", ev.Id); err != nil {
				return empty, err
			}
			if separate {
				return empty, ErrReceiveConflict
			}
		}
		if version >= 72 {
			var change bool
			if err := a.conn.QueryRowCtx(ctx, &change, "SELECT EXISTS(SELECT 1 FROM base_payout WHERE tx_hash=? AND (request_key LIKE 'merchant-change:%' OR request_key LIKE ?))", k.Signature, TreasuryMovePrefix+"%"); err != nil {
				return empty, err
			}
			if change {
				return empty, ErrReceiveConflict
			}
		}
	}
	if k.Network == chainassets.BaseSepolia && k.Kind == EVMLog && ev.AssetId == baseusdc.AssetID {
		if err := a.checkBaseDepositReservation(ctx, tx.EvidenceJson, ev.SourceOwner, ev.RecipientOwner); err != nil {
			return empty, err
		}
	}
	var tonAuth string
	tonColumn := "auth_hash"
	if k.Network == chainassets.TONTestnet && (k.Kind == TONIncoming || (k.Kind == TONJetton && ev.AssetId == chainassets.TONDepositTestUSDT)) {
		var version int
		if err := a.conn.QueryRowCtx(ctx, &version, "SELECT version FROM schema_migrations_business WHERE dirty=0"); err != nil {
			return empty, err
		}
		// A listener may store the delivery before the sending worker finishes
		// settlement. Keep the signed platform transfer out of customer matching.
		if version >= 153 {
			var internal bool
			if err := a.conn.QueryRowCtx(ctx, &internal, `SELECT EXISTS(SELECT 1 FROM chain_send_intent WHERE network=? AND sender=? AND recipient=? AND asset_id=? AND amount_atoms=?
 AND signed_boc IS NOT NULL AND request_key LIKE ? AND (recovery_receipt_hash=? OR recovery_receipt_hash=''))`, k.Network, ev.SourceOwner, ev.RecipientOwner, ev.AssetId, ev.AmountAtoms, TreasuryMovePrefix+"%", k.Signature); err != nil {
				return empty, err
			}
			if internal {
				return empty, ErrReceiveConflict
			}
		}
		if addr.Route != TONMemo && ((version >= 47 && k.Kind == TONIncoming) || (version >= 48 && k.Kind == TONJetton)) {
			tonAuth, err = tonDepositParentHash(tx.EvidenceJson)
			if k.Kind == TONJetton && tonAuth != "" {
				tonColumn = "jetton_payment_key"
				tonAuth = chainassets.TONJettonPaymentKey(ev.SourceOwner, tonAuth)
			}
			if err != nil {
				return empty, err
			}
		}
	}
	var nileReservation bool
	nativeNile := k.Kind == TRONTransfer && ev.AssetId == chainassets.TRONNileTRX
	tokenNile := k.Kind == TRONLog && ev.AssetId == chainassets.NileUSDT(chainassets.NileDepositUSDTContract).ID
	if k.Network == chainassets.TRONNile && (nativeNile || tokenNile) {
		var version int
		if err := a.conn.QueryRowCtx(ctx, &version, "SELECT version FROM schema_migrations_business WHERE dirty=0"); err != nil {
			return empty, err
		}
		if version >= 152 {
			var internal bool
			if err := a.conn.QueryRowCtx(ctx, &internal, "SELECT EXISTS(SELECT 1 FROM tron_payout WHERE network=? AND tx_id=? AND request_key LIKE ?)", k.Network, k.Signature, TreasuryMovePrefix+"%"); err != nil {
				return empty, err
			}
			if internal {
				return empty, ErrReceiveConflict
			}
		}
		nileReservation = (nativeNile && version >= 45) || (tokenNile && version >= 46)
	}
	if !row.MatchedEventId.Valid {
		// A request can accept one event and the unique index reserves each event globally.
		query := `UPDATE chain_receive_request SET matched_event_id=?
            WHERE id=? AND matched_event_id IS NULL AND NOT EXISTS (
                SELECT 1 FROM chain_receive_address WHERE network=? AND owner=?)`
		args := []any{ev.Id, row.Id, k.Network, ev.SourceOwner}
		if tonAuth != "" {
			query += " AND NOT EXISTS (SELECT 1 FROM ton_deposit_order WHERE " + tonColumn + "=?)"
			args = append(args, tonAuth)
		}
		if nileReservation {
			query += " AND NOT EXISTS (SELECT 1 FROM tron_deposit_order WHERE tx_id=?)"
			args = append(args, k.Signature)
		}
		_, err = a.conn.ExecCtx(ctx, query, args...)
		if receiveDuplicate(err) {
			return empty, ErrReceiveConflict
		}
		if err != nil {
			return empty, err
		}
	}
	found, err := a.Find(ctx, row.RequestKey)
	if err != nil {
		return empty, err
	}
	if tonAuth != "" && found.Event == nil {
		var reserved bool
		if err := a.conn.QueryRowCtx(ctx, &reserved, "SELECT EXISTS(SELECT 1 FROM ton_deposit_order WHERE "+tonColumn+"=?)", tonAuth); err != nil {
			return empty, err
		}
		if reserved {
			return empty, ErrReceiveConflict
		}
	}
	if nileReservation && found.Event == nil {
		var reserved bool
		if err := a.conn.QueryRowCtx(ctx, &reserved, "SELECT EXISTS(SELECT 1 FROM tron_deposit_order WHERE tx_id=?)", k.Signature); err != nil {
			return empty, err
		}
		if reserved {
			return empty, ErrReceiveConflict
		}
	}
	if found.Event == nil {
		return empty, fmt.Errorf("%w: platform source withheld", ErrReceiveMismatch)
	}
	if *found.Event != k {
		return empty, ErrReceiveConflict
	}
	if allocate {
		if _, err = a.conn.ExecCtx(ctx, "INSERT INTO chain_receipt_surplus(event_id,excess_atoms,split_event_id) VALUES(?,?,?)", ev.Id, found.ExcessAtoms, ev.Id); err != nil {
			return empty, err
		}
	}
	return found, nil
}

// Reserve the signed order nonce even if a different relayer submitted the call.
func (a *Attribution) checkBaseDepositReservation(ctx context.Context, raw, source, recipient string) error {
	var evidence struct{ Receipt baseReceipt }
	if err := json.Unmarshal([]byte(raw), &evidence); err != nil {
		return err
	}
	nonces, err := baseAuthorizationNonces(evidence.Receipt, source)
	if err != nil {
		return err
	}
	var version int
	if err := a.conn.QueryRowCtx(ctx, &version, "SELECT version FROM schema_migrations_business WHERE dirty=0"); err != nil {
		return err
	}
	if version < 43 {
		return nil
	}
	if version >= 71 {
		var reserved bool
		err := a.conn.QueryRowCtx(ctx, &reserved, `SELECT EXISTS(SELECT 1 FROM base_deposit_order WHERE tx_hash=?) OR EXISTS(SELECT 1 FROM base_payout WHERE tx_hash=? AND (request_key LIKE 'merchant-change:%' OR request_key LIKE ?))`, evidence.Receipt.TransactionHash, evidence.Receipt.TransactionHash, TreasuryMovePrefix+"%")
		if err != nil {
			return err
		}
		if reserved {
			return ErrReceiveConflict
		}
	}
	for _, nonce := range nonces {
		// Reserve signed independent receipts even before the listener has
		// processed them. A generic receive request cannot claim the same log.
		if _, _, ok := baseusdc.ReturnReference(nonce); ok && version >= combinedBaseUSDCReturnVersion {
			return ErrReceiveConflict
		}
		// The last 16 bytes locate a candidate. Only the complete signed nonce reserves it.
		id := hex.EncodeToString(nonce[16:])
		var beneficiary string
		err := a.conn.QueryRowCtx(ctx, &beneficiary, `SELECT COALESCE(snapshot_json->>'$.Beneficiary.Idx','') FROM deposit_quote_confirmation WHERE quote_idx=?
			AND JSON_UNQUOTE(JSON_EXTRACT(snapshot_json,'$.AssetID'))=?
			AND LOWER(JSON_UNQUOTE(JSON_EXTRACT(snapshot_json,'$.WalletAddress')))=?
			AND LOWER(JSON_UNQUOTE(JSON_EXTRACT(snapshot_json,'$.Recipient')))=?
			AND JSON_EXTRACT(snapshot_json,'$.BaseValidBefore')>0`, id, baseusdc.AssetID, source, recipient)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		expected, err := baseusdc.OrderNonce(id, beneficiary)
		if err != nil {
			return err
		}
		if nonce == expected {
			return ErrReceiveConflict
		}
	}
	return nil
}

// The standalone collector also supports business 32–38, which predate sponsor
// signatures. In newer databases a sponsor saved the ID before it could broadcast.
func (a *Attribution) checkSolDepositReservation(ctx context.Context, signature string) error {
	var schema struct {
		Version int64 `db:"version"`
		Dirty   bool  `db:"dirty"`
	}
	if err := a.conn.QueryRowCtx(ctx, &schema, "SELECT version,dirty FROM schema_migrations_business"); err != nil {
		return err
	}
	if schema.Dirty {
		return errors.New("cannot attribute SOL with a dirty business schema")
	}
	const firstSponsorSchema = 39
	if schema.Version < firstSponsorSchema {
		return nil
	}
	var reserved bool
	if err := a.conn.QueryRowCtx(ctx, &reserved, "SELECT EXISTS(SELECT 1 FROM sol_deposit_order WHERE tx_signature=?)", signature); err != nil {
		return err
	}
	if reserved {
		return ErrReceiveConflict
	}
	return nil
}
