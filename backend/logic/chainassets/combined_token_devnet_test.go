//go:build integration

package chainassets

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
)

// Public fixture wallets only. The RPC simulates the original unsigned message.
func TestCombinedUSDCDevnetFeePreview(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_USDC_PREVIEW") != "1" {
		t.Skip("set DEXWALLET_TEST_COMBINED_USDC_PREVIEW=1 for read-only public Devnet RPC")
	}
	checkCombinedTokenFeePreview(t, SolanaDevnetUSDC, "0.97", "7.216495")
}

func TestCombinedTestUSDTDevnetFeePreview(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_COMBINED_TEST_USDT_PREVIEW") != "1" {
		t.Skip("set DEXWALLET_TEST_COMBINED_TEST_USDT_PREVIEW=1 for read-only public Devnet RPC")
	}
	checkCombinedTokenFeePreview(t, SolanaDevnetTestUSDTPrefix+depositTestUSDTMint, "0.98", "7.142858")
}

func checkCombinedTokenFeePreview(t *testing.T, asset, usdPerToken, wantPrincipal string) {
	t.Helper()
	mint, ok := SolanaTokenMint(asset)
	if !ok {
		t.Fatal("unsupported test asset", asset)
	}
	const (
		payer         = "9ucco3Ath4uS71gyfHggdo9jXzUnhkRr5oPHp8qVUVGf"
		sponsor       = "DcfKLiLsSsoJrrf3t6QXwkjfUarE4yW5sKjzF7xBQkPN"
		collector     = "BS8ixAGFJDWJT5i92GSUw5zWt1x2TtENQG4HTQaHMkvr"
		unopenedOwner = "ChgLxYVNZWx1PJMxwT7WLaGtFhme7jgM4bo6uGwieinR"
	)
	for _, tc := range []struct {
		name, recipient string
		refund, create  bool
	}{
		{"payment_existing", collector, false, false}, {"payment_new", unopenedOwner, false, true},
		{"refund_existing", payer, true, false}, {"refund_recreate", unopenedOwner, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().Unix()
			ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
			defer cancel()
			endpoint := Endpoint{Network: SolanaDevnet, URL: "https://api.devnet.solana.com"}
			route := &SolanaDepositFeeConfig{FeePayer: sponsor, Recipient: tc.recipient}
			book := &DepositQuoteConfig{
				Version: "devnet-combined-token-probe", AsOf: now - 1, ValidUntil: now + 120,
				Assets: []DepositQuoteRate{{AssetID: SolanaDevnetSOL, USDPerCoin: "2000", EstimatedGas: "0"}, {AssetID: asset, USDPerCoin: usdPerToken, EstimatedGas: "0"}},
			}
			if asset == SolanaDevnetUSDC {
				book.SolanaUSDC, book.SolanaUSDCReviewAfter = route, time.Minute
			} else {
				endpoint.TestUSDTContract = mint
				book.SolanaTestUSDT, book.SolanaTestUSDTReviewAfter = route, time.Minute
			}
			s, err := New(Config{Timeout: 15 * time.Second, Networks: []Endpoint{endpoint}, DepositQuotes: book}, limitFunc(func(context.Context, int64) error { return nil }))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			var msg []byte
			var transfer solanaspl.Transfer
			var expectedFunding, quotedPaymentFee uint64
			if tc.refund {
				// Independent late receipt of 1.001234 tokens. The sponsor owns the test refund inventory.
				transfer, err = solanaspl.New(sponsor, tc.recipient, mint, "1001234", tc.create)
				if err != nil {
					t.Fatal(err)
				}
				if err = s.CheckSolanaTokenAccounts(ctx, transfer); err != nil {
					t.Fatal(err)
				}
				block, err := s.LatestSolanaBlock(ctx)
				if err != nil {
					t.Fatal(err)
				}
				msg, err = transfer.Message(block.Blockhash)
				if err != nil {
					t.Fatal(err)
				}
				if tc.create {
					if err = s.devnetRPC(ctx, "getMinimumBalanceForRentExemption", []any{legacyTokenAccountSize, map[string]string{"commitment": "confirmed"}}, &expectedFunding); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				// A $10 order with $3 paid from the balance. Exercise the production token message builder on $7.
				estimate, err := s.EstimateCombinedSol(ctx, 1, asset, "04677764173951804", "7.00", payer)
				if err != nil || estimate.InsufficientAsset {
					t.Fatal("funded token combined quote", err)
				}
				q, p, failure := estimate.Snapshot, estimate.Payment, estimate.FailureCapUSD
				expectedFeeUSD := decimal.New(p.Terms.FeeLamports, -9).Mul(decimal.NewFromInt(2000))
				price := decimal.RequireFromString(usdPerToken)
				if p.Principal.String() != wantPrincipal || p.Terms.TokenAssetID != asset || p.Terms.FeeLamports <= 0 || !failure.Equal(expectedFeeUSD.Truncate(2)) || p.ChargedFeeUSD.GreaterThan(expectedFeeUSD) || expectedFeeUSD.Sub(p.ChargedFeeUSD).GreaterThanOrEqual(price.Shift(-6)) {
					t.Fatalf("unexpected principal or gas recovery: %+v cap=%s", p, failure)
				}
				transfer, err = solanaspl.New(payer, tc.recipient, mint, strconv.FormatUint(p.Terms.TokenAtoms, 10), tc.create)
				if err != nil {
					t.Fatal(err)
				}
				quotedPaymentFee = uint64(p.Terms.FeeLamports)
				expectedFunding = uint64(p.Terms.MaxFundingLamports)
				msg, err = base64.StdEncoding.DecodeString(q.SolMessage)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("asset=%s USD balance principal=3.00 chain principal=%s fee=%s wallet total=%s separate failure cap=%s USD", asset, p.Principal, p.FeeQuantity, q.PayQuantity, failure.StringFixed(2))
			}
			if tc.create != (expectedFunding > 0) {
				t.Fatal("unexpected ATA funding quote", expectedFunding)
			}
			wantSignatures := byte(2) // Fee payer and token owner.
			if tc.refund {
				wantSignatures = 1
			} // The refund inventory belongs to the fee payer.
			if len(msg) == 0 || msg[0] != wantSignatures {
				t.Fatal("unexpected signer count")
			}
			actualFee := checkSimulatedToken(t, ctx, s, msg, transfer, sponsor, expectedFunding)
			if !tc.refund && quotedPaymentFee != actualFee {
				t.Fatal("network fee changed from original quote")
			}
		})
	}
}

type simulatedTokenAccount struct {
	Lamports uint64
	Owner    string
	Data     []string
}

func (a *simulatedTokenAccount) tokenAmount(t *testing.T, owner, mint string) uint64 {
	t.Helper()
	if a == nil {
		return 0
	}
	if a.Owner != solanaspl.Program || len(a.Data) != 2 || a.Data[1] != "base64" {
		t.Fatal("unexpected SPL account encoding or program")
	}
	raw, err := base64.StdEncoding.DecodeString(a.Data[0])
	// Legacy SPL Account layout: mint, authority, u64 amount; state at byte 108.
	if err != nil || len(raw) != legacyTokenAccountSize || base58.Encode(raw[:32]) != mint || base58.Encode(raw[32:64]) != owner || raw[108] != 1 {
		t.Fatal("unexpected mint, token owner or account state", err)
	}
	return binary.LittleEndian.Uint64(raw[64:72])
}

func checkSimulatedToken(t *testing.T, ctx context.Context, s *Service, msg []byte, tr solanaspl.Transfer, sponsor string, funding uint64) uint64 {
	t.Helper()
	keys := []string{sponsor, tr.SourceATA, tr.DestinationATA}
	if tr.Sender != sponsor {
		keys = append(keys, tr.Sender)
	}
	var before struct {
		Context struct{ Slot uint64 }
		Value   []*simulatedTokenAccount
	}
	if err := s.devnetRPC(ctx, "getMultipleAccounts", []any{keys, map[string]string{"encoding": "base64", "commitment": "confirmed"}}, &before); err != nil {
		t.Fatal(err)
	}
	if len(before.Value) != len(keys) || before.Value[0] == nil || before.Value[1] == nil || (before.Value[2] == nil) != tr.CreateATA {
		t.Fatal("fixture account state differs")
	}
	fee, err := s.messageFee(ctx, s.quotes.assets[SolanaDevnetSOL].network, msg)
	if err != nil || fee == 0 {
		t.Fatal("fee for exact message", err)
	}
	wire := make([]byte, 1+64*int(msg[0]))
	wire[0] = msg[0]
	wire = append(wire, msg...)
	var sim struct {
		Context struct{ Slot uint64 }
		Value   struct {
			Err      json.RawMessage
			Accounts []*simulatedTokenAccount
			Logs     []string
		}
	}
	options := map[string]any{"encoding": "base64", "sigVerify": false, "minContextSlot": before.Context.Slot, "commitment": "confirmed", "accounts": map[string]any{"addresses": keys, "encoding": "base64"}}
	if err = s.devnetRPC(ctx, "simulateTransaction", []any{base64.StdEncoding.EncodeToString(wire), options}, &sim); err != nil {
		t.Fatal(err)
	}
	after := sim.Value.Accounts
	if string(sim.Value.Err) != "null" || len(after) != len(keys) || after[0] == nil || after[1] == nil || after[2] == nil {
		t.Fatal("simulation", string(sim.Value.Err), sim.Value.Logs)
	}
	if tr.Sender != sponsor && (before.Value[3] == nil || after[3] == nil || before.Value[3].Lamports != after[3].Lamports) {
		t.Fatal("payment changed the token owner's SOL")
	}
	src := before.Value[1].tokenAmount(t, tr.Sender, tr.Mint)
	dst := before.Value[2].tokenAmount(t, tr.Recipient, tr.Mint)
	if src < tr.Amount || after[1].tokenAmount(t, tr.Sender, tr.Mint) != src-tr.Amount || after[2].tokenAmount(t, tr.Recipient, tr.Mint) != dst+tr.Amount {
		t.Fatal("token delta differs from authorized quantity")
	}
	var priorReserve uint64
	if before.Value[2] != nil {
		priorReserve = before.Value[2].Lamports
	}
	if after[2].Lamports != priorReserve+funding || before.Value[0].Lamports != after[0].Lamports+fee+funding {
		t.Fatal("sponsor debit or ATA funding differs")
	}
	t.Logf("slot=%d signatures=%d token_atoms=%d network_lamports=%d ATA_funding_lamports=%d", sim.Context.Slot, msg[0], tr.Amount, fee, funding)
	return fee
}
