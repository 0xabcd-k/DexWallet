package checkout

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
)

func TestShortfallMessage(t *testing.T) {
	raw, err := os.ReadFile("testdata/sol-shortfall.json")
	if err != nil {
		t.Fatal(err)
	}
	var sample struct {
		UserIdx, Message string
		Quote            types.SolShortfallItem
	}
	if err = json.Unmarshal(raw, &sample); err != nil {
		t.Fatal(err)
	}
	var v bo.SolShortfall
	q, err := json.Marshal(sample.Quote)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(q, &v); err != nil {
		t.Fatal(err)
	}
	v.AccountIdx = sample.UserIdx
	msg, err := v.Message()
	if err != nil || base64.StdEncoding.EncodeToString(msg) != sample.Message || shortfallItem(v) != sample.Quote {
		t.Fatal("App and server disagree", err)
	}
	v.FeeUSD = "0.02"
	if _, err = v.Message(); err == nil {
		t.Fatal("excess fee")
	}
	v.FeeUSD, v.SOLUSD = "0.00", "99"
	if _, err = v.Message(); err != nil {
		t.Fatal("fee below a cent", err)
	}
}

func TestTokenShortfallMessages(t *testing.T) {
	raw, err := os.ReadFile("testdata/spl-shortfalls.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		UserIdx, Message string
		Quote            json.RawMessage
	}
	if err = json.Unmarshal(raw, &cases); err != nil || len(cases) != 2 {
		t.Fatal(err)
	}
	for _, sample := range cases {
		var v bo.SolShortfall
		var item types.SolShortfallItem
		if err = json.Unmarshal(sample.Quote, &v); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(sample.Quote, &item); err != nil {
			t.Fatal(err)
		}
		v.AccountIdx = sample.UserIdx
		msg, e := v.Message()
		if e != nil || base64.StdEncoding.EncodeToString(msg) != sample.Message || shortfallItem(v) != item {
			t.Fatal(v.AssetID, e)
		}
		v.Mint = v.Collector
		if _, e = v.Message(); e == nil {
			t.Fatal("wrong mint accepted")
		}
	}
}
