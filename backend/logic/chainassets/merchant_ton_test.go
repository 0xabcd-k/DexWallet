package chainassets

import (
	"encoding/json"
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
