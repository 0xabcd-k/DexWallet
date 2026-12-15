package chainassets

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

func merchantTestW5(raw string, payload *cell.Cell) tonW5Account {
	s := payload.BeginParse()
	s.MustLoadSlice(96) // W5 opcode, wallet ID, deadline
	return tonW5Account{addr: address.MustParseRawAddr(raw), seqno: s.MustLoadUInt(32)}
}

func TestTONMerchantReceiptBelongsToOriginalOrder(t *testing.T) {
	var capture struct {
		Head  int64
		Trace tonDepositTrace
	}
	b, err := os.ReadFile("testdata/ton-native-merchant-preview.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &capture); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(capture.Head, 0)
	root, err := capture.Trace.readTransaction(1)
	if err != nil {
		t.Fatal(err)
	}
	middle, err := capture.Trace.Children[0].readTransaction(1)
	if err != nil {
		t.Fatal(err)
	}
	relay := middle.IO.In.Msg.(*tlb.InternalMessage)
	advance := uint32(relay.Amount.Nano().Uint64())
	user := merchantTestW5(tonDepositUser, relay.Body)
	platform := merchantTestW5(tonDepositPlatform, root.IO.In.Msg.(*tlb.ExternalMessage).Body)
	total := decimal.RequireFromString("0.011224184")
	blank := make([]byte, 64)
	for _, order := range []string{"merchant-test-01", "merchant-test-02", ""} {
		body := cell.BeginCell().EndCell()
		if order != "" {
			body, err = tonMerchantComment(order)
			if err != nil {
				t.Fatal(err)
			}
		}
		m, err := buildTONRelayWithBody(user, platform, nil, total.Shift(9).BigInt(), uint32(at.Add(tonRelayValidity).Unix()), advance, body, blank, blank)
		if err != nil {
			t.Fatal(err)
		}
		budget, err := capture.Trace.budget(m, user, platform, nil, total, at, true)
		if order != "merchant-test-01" {
			if err == nil {
				t.Fatalf("accepted original receipt for order %q", order)
			}
			continue
		}
		if err != nil || budget.network.Sub(budget.platformStorage).String() != "0.00122417" {
			t.Fatalf("unexpected original fee: %+v %v", budget, err)
		}
		other, err := tonMerchantComment("merchant-test-02")
		if err != nil {
			t.Fatal(err)
		}
		m.paymentBody = other
		if _, err = capture.Trace.budget(m, user, platform, nil, total, at, true); err == nil {
			t.Fatal("credited a payment leg with another order comment")
		}
	}
}

func TestTONMerchantChangeReachesOriginalWalletInFull(t *testing.T) {
	var sample struct {
		Head                               int64
		Change, W5StorageAllowance, Budget decimal.Decimal
		Attempts                           []struct {
			BOC   string
			Trace tonDepositTrace
		}
	}
	data, err := os.ReadFile("testdata/ton-merchant-change-fees.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &sample); err != nil {
		t.Fatal(err)
	}
	for _, mismatch := range []bool{false, true} {
		index := 0
		s := service(t, TONTestnet, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" || r.URL.Path != "/v2/traces/emulate" || r.URL.Query().Get("ignore_signature_check") != "true" || index >= len(sample.Attempts) {
				t.Errorf("unexpected change request %d", index)
				w.WriteHeader(400)
				return
			}
			var args struct{ BOC string }
			if err := json.NewDecoder(r.Body).Decode(&args); err != nil || args.BOC != sample.Attempts[index].BOC {
				t.Error("wrong return transfer", err)
				w.WriteHeader(400)
				return
			}
			tr := sample.Attempts[index].Trace
			if mismatch && index > 0 {
				tr = sample.Attempts[0].Trace
			}
			index++
			json.NewEncoder(w).Encode(tr)
		})
		first, err := sample.Attempts[0].Trace.readTransaction(1)
		if err != nil {
			t.Fatal(err)
		}
		payload := first.IO.In.Msg.(*tlb.ExternalMessage).Body.BeginParse()
		payload.MustLoadSlice(96)
		src := tonW5Account{addr: address.MustParseRawAddr(tonDepositPlatform), seqno: payload.MustLoadUInt(32), balance: decimal.NewFromInt(2)}
		dst := tonW5Account{addr: address.MustParseRawAddr(tonDepositUser)}
		ep := s.endpoints[TONTestnet]
		actual, err := s.estimateTONMerchantChange(context.Background(), Network{ID: TONTestnet, Family: TON, Testnet: true}, ep, src, dst, sample.Change, time.Unix(sample.Head, 0), sample.W5StorageAllowance)
		if mismatch {
			if err == nil {
				t.Fatal("accepted the first transfer receipt for the increased amount")
			}
		} else if err != nil || !actual.budget.Equal(sample.Budget) || index != len(sample.Attempts) {
			t.Fatal(actual, err, index)
		}
	}
}

func TestMerchantTONUSDTOrderTrace(t *testing.T) {
	var capture struct {
		Head  int64
		Trace tonDepositTrace
	}
	raw, err := os.ReadFile("testdata/ton-usdt-merchant-preview.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &capture); err != nil {
		t.Fatal(err)
	}
	trace := capture.Trace
	root, err := trace.readTransaction(1)
	if err != nil {
		t.Fatal(err)
	}
	mid, err := trace.Children[0].readTransaction(1)
	if err != nil {
		t.Fatal(err)
	}
	relay := mid.IO.In.Msg.(*tlb.InternalMessage)
	platform := merchantTestW5(tonDepositPlatform, root.IO.In.Msg.(*tlb.ExternalMessage).Body)
	user := merchantTestW5(tonDepositUser, relay.Body)
	advance := uint32(relay.Amount.Nano().Uint64() - tonJettonActionNano)
	token := &tonDepositJetton{sender: address.MustParseRawAddr("0:90a51a0fd3524a8db2fd03b66567fa3c4c6f5b2153df8340558a440e10e897c2"), receiver: address.MustParseRawAddr("0:db0cadcf093b72ab1d5cdd0db6daec3be55fab0c6a0665a99cbdc561a81248a0"), receiverActive: true}
	at := time.Unix(capture.Head, 0)
	quantity := decimal.RequireFromString("0.027647")
	for _, order := range []string{"merchant-usdt-test-01", "merchant-usdt-test-02", ""} {
		body := cell.BeginCell().EndCell()
		if order != "" {
			body, err = tonMerchantComment(order)
			if err != nil {
				t.Fatal(err)
			}
		}
		m, err := buildTONRelayWithBody(user, platform, token, quantity.Shift(6).BigInt(), uint32(at.Add(tonRelayValidity).Unix()), advance, body, make([]byte, 64), make([]byte, 64))
		if err != nil {
			t.Fatal(err)
		}
		b, err := trace.budget(m, user, platform, token, quantity, at, true)
		if order != "merchant-usdt-test-01" {
			if err == nil {
				t.Fatalf("accepted merchant trace for %q", order)
			}
			continue
		}
		if err != nil || b.network.Sub(b.platformStorage).String() != "0.003557814" || b.senderPaid.String() != "0.000010823" || !b.reserve.IsZero() {
			t.Fatal(b, err)
		}
	}
}

// The simulated merchant order pays only the part that was not already taken in TON.
func TestMerchantJettonAmountWithWalletPaidGas(t *testing.T) {
	at := time.Unix(1796704696, 0)
	s := service(t, TONTestnet, nil, func(c *Config) {
		c.Networks[0].TestUSDTContract = TONDepositTestMaster
		c.DepositQuotes = &DepositQuoteConfig{
			Version: "merchant-sizing", AsOf: at.Unix() - 1, ValidUntil: at.Unix() + 60,
			Assets: []DepositQuoteRate{{TONTestnetNative, "2", "0.001"}, {TONDepositTestUSDT, "0.98", "0.001"}},
		}
	})
	prices, err := s.depositPrices(context.Background(), TONDepositTestUSDT, at)
	if err != nil {
		t.Fatal(err)
	}
	gas := decimal.RequireFromString("0.003557839")
	for _, tc := range []struct{ paid, total string }{
		{"0.000010823", "0.027647"}, {"0.003557839", "0.020409"},
	} {
		q, err := s.depositQuote(TONDepositTestUSDT, depositAmount{usd: "0.02", merchantOrder: "merchant-usdt-test-01"}, gas, decimal.RequireFromString(tc.paid), at, prices)
		if err != nil || q.PayQuantity != tc.total || q.NetUSD != "0.02" {
			t.Fatal(tc, q, err)
		}
	}
}

func TestMerchantJettonChangeQuote(t *testing.T) {
	var sample struct {
		Head                     int64
		Payment                  []byte
		Change, Network, Reserve decimal.Decimal
		Trace                    tonDepositTrace
	}
	data, err := os.ReadFile("testdata/ton-usdt-merchant-change.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &sample); err != nil {
		t.Fatal(err)
	}
	main, err := cell.FromBOC(sample.Payment)
	if err != nil {
		t.Fatal(err)
	}
	query := binary.BigEndian.Uint64(main.Hash()[:8])
	root, err := sample.Trace.readTransaction(1)
	if err != nil {
		t.Fatal(err)
	}
	platform := merchantTestW5(tonDepositPlatform, root.IO.In.Msg.(*tlb.ExternalMessage).Body)
	platform.balance = decimal.NewFromInt(1)
	payer := tonW5Account{addr: address.MustParseRawAddr(tonDepositUser)}
	token := tonDepositJetton{
		sender:           address.MustParseRawAddr("0:90a51a0fd3524a8db2fd03b66567fa3c4c6f5b2153df8340558a440e10e897c2"),
		receiver:         address.MustParseRawAddr("0:db0cadcf093b72ab1d5cdd0db6daec3be55fab0c6a0665a99cbdc561a81248a0"),
		senderCanReceive: true, receiverCanSend: true, receiverBalance: decimal.NewFromInt(1),
	}
	s := service(t, TONTestnet, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v2/traces/emulate" || r.URL.Query().Get("ignore_signature_check") != "true" {
			t.Error("unexpected return request", r.Method, r.URL)
		}
		json.NewEncoder(w).Encode(sample.Trace)
	})
	quote := func(amount decimal.Decimal, id uint64) (tonMerchantChange, error) {
		return s.estimateTONMerchantJettonChange(context.Background(), Network{ID: TONTestnet, Family: TON, Testnet: true}, s.endpoints[TONTestnet], platform, payer, &token, amount, id, time.Unix(sample.Head, 0))
	}
	q, err := quote(sample.Change, query)
	if err != nil || !q.network.Equal(sample.Network) || !q.reserve.Equal(sample.Reserve) {
		t.Fatal(q, err)
	}
	if _, err = quote(sample.Change.Add(decimal.New(1, -tonJettonDecimals)), query); err == nil {
		t.Fatal("accepted a receipt for one atom less than the full change")
	}
	if _, err = quote(sample.Change, query+1); err == nil {
		t.Fatal("accepted a return receipt for another main transfer")
	}
	token.receiverBalance = decimal.Zero
	if _, err = quote(sample.Change, query); err == nil {
		t.Fatal("quoted a return without platform inventory")
	}
	q, err = quote(decimal.Zero, query)
	if err != nil || !q.network.IsZero() || !q.reserve.IsZero() {
		t.Fatal("zero change must require no return", q, err)
	}
}

func TestMerchantJettonSettlement(t *testing.T) {
	q := DepositPreview{
		AssetID: TONDepositTestUSDT, MerchantOrderIdx: "00277032751826036", TargetUSD: "12.50",
		USDPerCoin: "625", PayDecimals: 6, PayQuantity: "0.02718", GasAssetID: TONTestnetNative,
		GasUSDPerCoin: "1250", EstimatedGas: "0.0036", EstimatedSenderPaidGas: "0.00001",
		GasUSD: "4.5", TONFailureFeeCapUSD: "4.48", WalletFeePreview: true,
		TON: &TONDepositTerms{SeparatePlatformStorage: true},
	}
	for _, tc := range []struct {
		name                   string
		total, storage, paid   int64
		chargedUSD, changeUSDT string
	}{
		{"deduct storage and wallet contribution", 3401000, 1000, 20000, "4.225", "0.00042"},
		{"above budget", 3800000, 500, 0, "4.4875", "0"},
		{"wallet paid in full", 2500000, 1000, 2499000, "0", "0.00718"},
		{"sub-atom network cost", 10499, 1000, 9000, "0", "0.00718"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			charged, due, err := q.MerchantJettonSettlement("27180", tc.total, tc.storage, tc.paid)
			if err != nil || charged.String() != tc.chargedUSD || due.String() != tc.changeUSDT {
				t.Fatalf("charged %s USD, due %s USDT: %v", charged, due, err)
			}
		})
	}
	if _, _, err := q.MerchantJettonSettlement("27179", 1000, 0, 0); err == nil {
		t.Fatal("accepted partial merchant receipt")
	}
	if _, _, err := q.MerchantJettonSettlement("27180", 1000, 700, 400); err == nil {
		t.Fatal("accepted wallet contribution exceeding attributable fees")
	}
}

// The App uses the same public, unsigned W5 sample. The user transfer may be
// identical for two orders with the same shortfall, but their grants must differ.
func TestCombinedJettonMerchantTerms(t *testing.T) {
	var sample struct {
		Quote struct {
			MerchantTONUSDTPreview
			QuoteIdx, TonAuthorizationHash, BalanceUSD, ChainUSD, GasUSD, FailureBudgetUSD, ChangeBudgetUSD string
		}
		OrderDigest string
	}
	raw, err := os.ReadFile("../chainreceipt/testdata/ton-combined-usdt-signing.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &sample); err != nil {
		t.Fatal(err)
	}
	m := sample.Quote
	q := DepositPreview{
		AssetID: TONDepositTestUSDT, MerchantOrderIdx: m.OrderIdx, QuoteIdx: m.QuoteIdx,
		CombinedBalanceUSD: m.BalanceUSD, TargetUSD: m.ChainUSD, USDPerCoin: m.USDPerUSDT,
		PayQuantity: m.TotalUSDT, PayDecimals: tonJettonDecimals, WalletFeePreview: true,
		GasAssetID: TONTestnetNative, GasUSDPerCoin: m.USDPerTON, GasUSD: m.GasUSD, MaxGas: m.GasBudgetTON,
		EstimatedGas: m.GasBudgetTON, EstimatedSenderPaidGas: m.WalletPaidTON, ExpiresAt: m.ExpiresAt,
		TONFailureFeeCapUSD: m.FailureBudgetUSD, TONChangeCapUSD: m.ChangeBudgetUSD,
		TONChangeReserve: m.ChangeReserveTON, TONChangeBudget: m.ChangeNetworkTON,
		EmulatedMessageHash: m.EmulatedMessageHash, TON: &TONDepositTerms{SeparatePlatformStorage: true, AuthorizationHash: m.TonAuthorizationHash},
	}
	digest := q.TONOrderDigest()
	if hex.EncodeToString(digest[:]) != sample.OrderDigest {
		t.Fatal("different App and server USDT order digests")
	}
	// Modeled final cost includes platform storage and wallet-paid TON.
	charged, due, err := q.MerchantJettonSettlement("19225", 3000000, 1000, 21223)
	if err != nil || charged.String() != "1.86111" || due.String() != "0.000583" {
		t.Fatal(charged, due, err)
	}
	for _, balance := range []string{"", "4.00"} {
		q.CombinedBalanceUSD = balance
		if q.TONOrderDigest() == digest {
			t.Fatal("accepted original digest with different USD grant")
		}
	}
}
