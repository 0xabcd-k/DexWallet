package chainassets

import (
	"context"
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
	account := func(raw string, payload *cell.Cell) tonW5Account {
		s := payload.BeginParse()
		s.MustLoadSlice(96) // W5 opcode, wallet ID, deadline
		return tonW5Account{addr: address.MustParseRawAddr(raw), seqno: s.MustLoadUInt(32)}
	}
	user := account(tonDepositUser, relay.Body)
	platform := account(tonDepositPlatform, root.IO.In.Msg.(*tlb.ExternalMessage).Body)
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
