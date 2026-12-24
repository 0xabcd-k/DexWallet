//go:build integration

package integration

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const baseSurplusIncomingWei = 30000000000000
const baseSurplusPrincipalWei = "10000000000000"
const baseSurplusIncomingUSDC = 150000
const baseSurplusPrincipalUSDC = "100000"
const baseSurplusLimit = 10000000000000

func surplusSepolia(t *testing.T) (*chainassets.Service, *ecdsa.PrivateKey, *ecdsa.PrivateKey) {
	t.Helper()
	raw, e := os.ReadFile(os.Getenv("DEXWALLET_TEST_BASE_DEPOSIT_KEY_FILE"))
	if e != nil {
		t.Fatal(e)
	}
	defer clear(raw)
	var keys struct{ Sponsor, User string }
	if json.Unmarshal(raw, &keys) != nil {
		t.Fatal("dedicated Base test keys required")
	}
	load := func(raw, address string) *ecdsa.PrivateKey {
		k, e := crypto.HexToECDSA(strings.TrimPrefix(raw, "0x"))
		if e != nil || !strings.EqualFold(crypto.PubkeyToAddress(k.PublicKey).Hex(), address) {
			t.Fatal("wrong Base test wallet")
		}
		return k
	}
	now := time.Now().Unix()
	chain, e := chainassets.New(chainassets.Config{Timeout: 20 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: "https://sepolia.base.org"}}, DepositQuotes: &chainassets.DepositQuoteConfig{
		Version: "base-surplus-test", AsOf: now - 10, ValidUntil: now + 3600,
		BaseETHExecutionWindow: time.Minute, BaseETH: &chainassets.BaseDepositFeeConfig{FeePayer: settlementBaseTreasury, Recipient: settlementBaseTreasury},
		BaseUSDCExecutionWindow: time.Minute, BaseUSDC: &chainassets.BaseDepositFeeConfig{FeePayer: settlementBaseTreasury, Recipient: settlementBaseTreasury},
		Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.BaseSepoliaETH, USDPerCoin: "2400", EstimatedGas: "0"}, {AssetID: baseusdc.AssetID, USDPerCoin: "0.98", EstimatedGas: "0"}},
	}}, wdTestLimiter{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { chain.Close() })
	return chain, load(keys.User, settlementBaseWallet), load(keys.Sponsor, settlementBaseTreasury)
}

// A separate opt-in transaction funds the test receipt. Never reissue it to
// recover an interrupted refund. Reuse the original finalized hash instead.
func TestBaseSurplusIncomingSepolia(t *testing.T) {
	sendBaseSurplusIncoming(t, chainassets.BaseSepoliaETH, baseSurplusIncomingWei, "DEXWALLET_TEST_BASE_SURPLUS_INCOMING_NONCE")
}

func TestBaseUSDCSurplusIncomingSepolia(t *testing.T) {
	sendBaseSurplusIncoming(t, baseusdc.AssetID, baseSurplusIncomingUSDC, "DEXWALLET_TEST_BASE_USDC_SURPLUS_INCOMING_NONCE")
}

func sendBaseSurplusIncoming(t *testing.T, asset string, atoms int64, nonceEnv string) {
	t.Helper()
	expected := os.Getenv(nonceEnv)
	if expected == "" {
		t.Skip("explicit dedicated Base Sepolia payer nonce required")
	}
	chain, user, _ := surplusSepolia(t)
	ctx := context.Background()
	limit := big.NewInt(baseSurplusLimit)
	env, until, e := chain.MerchantBaseChangeEnvelope(ctx, asset, settlementBaseWallet, settlementBaseTreasury, big.NewInt(atoms), limit)
	if e != nil {
		t.Fatal(e)
	}
	if strconv.FormatUint(env.Nonce, 10) != expected {
		t.Fatal("incoming nonce changed")
	}
	signed, e := types.SignNewTx(user, types.NewLondonSigner(big.NewInt(chainassets.BaseSepoliaChainID)), env)
	if e != nil {
		t.Fatal(e)
	}
	if e = chain.CheckBaseChangeBudget(ctx, signed, settlementBaseWallet, limit); e != nil || !time.Now().Before(until) {
		t.Fatal("incoming cost", e)
	}
	t.Log("Incoming", signed.Hash().Hex())
	send := chain.SubmitBaseETH
	if asset == baseusdc.AssetID {
		send = chain.SubmitBaseUSDC
	}
	if e = send(ctx, signed); e != nil {
		t.Fatal(e)
	}
}

// A timeout on a single RPC is inconclusive. Keep the original hash and
// bound all further reads by the live test context.
func waitForBaseReceipt(ctx context.Context, err error) bool {
	return ctx.Err() == nil && (errors.Is(err, chainreceipt.ErrUnconfirmed) || errors.Is(err, context.DeadlineExceeded))
}

func TestBaseETHSurplusSepolia(t *testing.T) {
	testBaseSurplusSepolia(t, "DEXWALLET_TEST_BASE_SURPLUS_", nil)
}

func TestBaseUSDCSurplusSepolia(t *testing.T) {
	const prefix = "DEXWALLET_TEST_BASE_USDC_SURPLUS_"
	if os.Getenv(prefix+"INCOMING_HASH") == "" {
		t.Skip("explicit USDC Transfer required")
	}
	index, e := strconv.Atoi(os.Getenv(prefix + "LOG_INDEX"))
	if e != nil || index < 0 {
		t.Fatal("specify incoming Transfer log index")
	}
	testBaseSurplusSepolia(t, prefix, &index)
}

func testBaseSurplusSepolia(t *testing.T, prefix string, logIndex *int) {
	incoming, nonce := os.Getenv(prefix+"INCOMING_HASH"), os.Getenv(prefix+"PAYOUT_NONCE")
	if incoming == "" || nonce == "" {
		t.Skip("explicit incoming hash and one-time treasury nonce required")
	}
	chain, user, key := surplusSepolia(t)
	name, asset, kind := "eth_surplus_live", chainassets.BaseSepoliaETH, chainreceipt.EVMValue
	gross, principal, excess := int64(baseSurplusIncomingWei), baseSurplusPrincipalWei, int64(20000000000000)
	convert := func(wei *big.Int) *big.Int { return new(big.Int).Set(wei) }
	if logIndex != nil {
		name, asset, kind = "usdc_surplus_live", baseusdc.AssetID, chainreceipt.EVMLog
		gross, principal, excess = baseSurplusIncomingUSDC, baseSurplusPrincipalUSDC, 50000
		// Independently check both fixture prices and six-decimal truncation.
		convert = func(wei *big.Int) *big.Int {
			return new(big.Int).Quo(new(big.Int).Mul(wei, big.NewInt(240000)), big.NewInt(98000000000000))
		}
	}
	root, db, _, s, _ := settlementFixture(t, name, false)
	ctx, cancel := context.WithTimeout(root, 90*time.Minute)
	defer cancel()
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
	conn := sqlx.NewSqlConnFromDB(db)
	receipts := chainreceipt.NewBase(conn, transaction.New(db), chain)
	req := chainreceipt.BaseRequest{Network: chainassets.BaseSepolia, Hash: incoming, LogIndex: logIndex, AssetID: asset, Recipient: settlementBaseTreasury, Atoms: strconv.FormatInt(gross, 10)}
	var entry chainreceipt.Stored
	var e error
	for {
		entry, e = receipts.Record(ctx, req)
		if e == nil {
			break
		}
		if !waitForBaseReceipt(ctx, e) {
			t.Fatal("original payment", e)
		}
		time.Sleep(30 * time.Second)
	}
	if entry.Receipt.Event.SourceOwner != settlementBaseWallet || entry.Receipt.Event.Kind != kind {
		t.Fatal("wrong test payment")
	}
	t.Log("Finalized incoming", entry.Receipt.Transaction.Slot, incoming)
	cmd := prepareSurplusReview(t, ctx, db, s, admin, entry.Receipt, principal)
	if e = s.ReviewSurplus(ctx, admin, cmd, "", bo.SurplusPayer); e != nil {
		t.Fatal(e)
	}
	if n, e := chain.PendingBaseNonce(ctx, settlementBaseTreasury); e != nil || strconv.FormatUint(n, 10) != nonce {
		t.Fatal("dedicated treasury nonce changed", n, e)
	}
	actor, access := baseSurplusReader(t, s, user, req.AssetID)
	q, e := s.QuoteBaseSurplus(ctx, chain, actor, access, cmd.EventIdx)
	if e != nil || q.Incoming != incoming || q.Sponsor != settlementBaseTreasury || q.Wallet != settlementBaseWallet || q.PendingAtoms != strconv.FormatInt(excess, 10) || q.Asset != asset || q.ChargedAtoms != "0" {
		t.Fatal("quote", q, e)
	}
	budget, ok := new(big.Int).SetString(q.BudgetWei, 10)
	if !ok || q.TotalCapAtoms != convert(budget).String() || new(big.Int).Sub(big.NewInt(excess), convert(budget)).String() != q.NetAtoms {
		t.Fatal("wrong authorized amount")
	}
	if _, e = s.AuthorizeBaseSurplus(ctx, actor, q.EventIdx, q.QuoteIdx, signSurplusETH(t, user, q.Message())); e != nil {
		t.Fatal(e)
	}
	v, e := s.BaseSurplusReturns().Sign(ctx, chain, q.QuoteIdx, key, big.NewInt(baseSurplusLimit))
	if e != nil || v.State != bo.SurplusPaying {
		t.Fatal("sign", e)
	}
	var actualNonce string
	if e = db.QueryRow("SELECT nonce FROM base_payout WHERE tx_hash=?", v.Outgoing).Scan(&actualNonce); e != nil || actualNonce != nonce {
		t.Fatal("wrong signed nonce", actualNonce, e)
	}
	hash := v.Outgoing
	t.Log("Outgoing", hash, "net", q.NetAtoms, "cap", q.BudgetWei)
	exec := bo.NewSepoliaSurplusReturns(db)
	for {
		v, e = exec.Step(ctx, chain, q.QuoteIdx, hash)
		if e == nil && v.State != bo.SurplusPaying {
			break
		}
		if ctx.Err() != nil || e != nil && !waitForBaseReceipt(ctx, e) && !errors.Is(e, chainsend.ErrOutcomeUnknown) && !errors.Is(e, chainsend.ErrBaseNonceChanged) {
			t.Fatal("observation", e)
		}
		time.Sleep(30 * time.Second)
	}
	ix := 0
	if logIndex != nil {
		if e = db.QueryRow("SELECT transfer_log_index FROM base_payout WHERE tx_hash=?", hash).Scan(&ix); e != nil {
			t.Fatal(e)
		}
	}
	paid, e := receipts.Find(ctx, req.Network, hash, kind, ix)
	if e != nil || paid.Event.Atoms != q.NetAtoms || paid.Event.RecipientOwner != q.Wallet || paid.Transaction.FeePayer != q.Sponsor {
		t.Fatal("delivery", e)
	}
	fee, ok := new(big.Int).SetString(paid.Transaction.FeeAtoms, 10)
	if !ok || fee.Sign() <= 0 || fee.Cmp(budget) > 0 || v.ChargedAtoms != convert(fee).String() || v.PendingAtoms != new(big.Int).Sub(convert(budget), convert(fee)).String() {
		t.Fatal("fee settlement", v)
	}
	again, e := bo.NewSepoliaSurplusReturns(db).Step(ctx, chain, q.QuoteIdx, hash)
	if e != nil || v != again {
		t.Fatal("recovery", e)
	}
	var submits, vouchers int
	if e = db.QueryRow("SELECT SUM(attempts),(SELECT COUNT(*) FROM ledger_voucher) FROM base_payout").Scan(&submits, &vouchers); e != nil || submits != 1 || vouchers != 0 {
		t.Fatal("unexpected duplicate or USD change", submits, vouchers, e)
	}
	t.Log("Verified", paid.Transaction.Slot, v.State, "index", ix, "wei", fee.String(), "actual", v.ChargedAtoms, "pending", v.PendingAtoms, "submits", submits)
}
