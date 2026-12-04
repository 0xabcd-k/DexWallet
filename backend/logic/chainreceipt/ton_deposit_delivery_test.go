package chainreceipt

import (
	"encoding/base64"
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

var tonDeliverySamples = []struct{ name, receive, atoms string }{
	{"ton-self-deposit-credit", "5b86570add84a2352170449bb97df2d1f1fd04c115f701ae0718b3339695570f", "11163323"},
	{"ton-beneficiary-deposit", "dc81ce9224b0a3d87b722e072d9853ec13e75b905635f02ac806978ed6b41fc0", "11171581"},
	{"ton-self-deposit-jetton-repeat", "5099fb25a3edbfe2351a110ba47d9922fab538c502b67dff17146956498b6a86", "17443"},
	{"ton-jetton-beneficiary-deposit", "bda67c20ed8542602fdf6e4a3c615e3f9a621155c1581bf4bb5e791dcb3ee715", "17456"},
}

type tonDeliveryFixture struct {
	Quote                         chainassets.DepositPreview
	UserSignature, OrderSignature string
	Evidence                      chainassets.TONEvidence
}

func loadTONDelivery(t *testing.T, name string) tonDeliveryFixture {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var f tonDeliveryFixture
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestTONDepositDelivery(t *testing.T) {
	for _, c := range tonDeliverySamples {
		t.Run(c.name, func(t *testing.T) {
			f := loadTONDelivery(t, c.name)
			r, err := f.Quote.BindTONDeposit(f.UserSignature, f.OrderSignature)
			if err != nil {
				t.Fatal(err)
			}
			e := f.Evidence
			var notification json.RawMessage
			payerRaw := &e.Parent
			if j := r.Jetton; j != nil {
				payerRaw = &e.Dispatch
				var trace struct{ Traces []tonCenterTrace }
				if err = json.Unmarshal(e.Trace, &trace); err != nil {
					t.Fatal(err)
				}
				for _, raw := range trace.Traces[0].Transactions {
					var tx tonTransaction
					if err = json.Unmarshal(raw, &tx); err != nil {
						t.Fatal(err)
					}
					var target *json.RawMessage
					switch strings.ToLower(tx.Account) {
					case r.Sender:
						target = &e.Dispatch
					case j.SenderWallet:
						target = &e.Parent
					case j.ReceiverWallet:
						target = &e.Transaction
					}
					if tx.In != nil && tx.In.Content != nil {
						h, err := tonHash(tx.In.Content.Hash)
						if err != nil {
							t.Fatal(err)
						}
						if h == j.NotificationHash {
							target = &notification
						}
					}
					if target != nil {
						*target, err = json.Marshal(map[string][]json.RawMessage{"transactions": {raw}})
						if err != nil {
							t.Fatal(err)
						}
					}
				}
				// Supply the independent sender wallet getter as the reader does.
				w := cell.BeginCell().MustStoreAddr(address.MustParseRawAddr(j.SenderWallet)).EndCell()
				e.SenderWallet, _ = json.Marshal(map[string]any{"exit_code": 0, "stack": []map[string]string{{"type": "cell", "value": base64.StdEncoding.EncodeToString(w.ToBOC())}}})
			}
			payer, err := tonOneTransaction(*payerRaw)
			if err != nil {
				t.Fatal(err)
			}
			if err = normalizeTONTransaction(chainassets.TONTestnet, &payer, false); err != nil {
				t.Fatal(err)
			}
			match := chainassets.TONAuthorizationMatch{PayerTx: payer.Hash, RelayAddress: payer.In.Source, PaymentForwarded: true, PaymentMessageHash: (*payer.Out)[0].Hash}
			d, err := verifyTONDepositDelivery(r, match, e)
			if err != nil || d.Status != TONDeliveryReceived || d.ReceiveTx != c.receive || d.Atoms != c.atoms || d.AssetID != f.Quote.AssetID {
				t.Fatal(d, err)
			}

			t.Run("other relay", func(t *testing.T) {
				alt, proof := match, e
				alt.RelayAddress = "0:" + strings.Repeat("1", 64)
				alt.PayerTx = strings.Repeat("2", 64)
				payerRaw := &proof.Parent
				if r.Jetton != nil {
					payerRaw = &proof.Dispatch
				}
				editTON(payerRaw, func(tx map[string]any) {
					tx["hash"] = alt.PayerTx
					tx["in_msg"].(map[string]any)["source"] = alt.RelayAddress
				})
				d, err := verifyTONDepositDelivery(r, alt, proof)
				if err != nil || d.Status != TONDeliveryReceived || d.ReceiveTx != c.receive {
					t.Fatal(d, err)
				}
			})
			for _, change := range []string{"index lag", "other payment same amount", "different payer transaction", "unfinalized receive", "different amount", "wrong block"} {
				t.Run(change, func(t *testing.T) {
					request, badMatch, proof := r, match, e
					switch change {
					case "index lag":
						proof.Transaction = nil
					case "other payment same amount":
						badMatch.PaymentMessageHash = strings.Repeat("0", 64)
					case "different payer transaction":
						badMatch.PayerTx = strings.Repeat("0", 64)
					case "unfinalized receive":
						editTON(&proof.Transaction, func(tx map[string]any) { tx["finality"] = "pending" })
					case "different amount":
						request.Atoms = new(big.Int).Add(r.Atoms, big.NewInt(1))
					case "wrong block":
						proof.Block = json.RawMessage(`{"blocks":[]}`)
					}
					d, err := verifyTONDepositDelivery(request, badMatch, proof)
					if err == nil || d.Status != TONDeliveryPending || d.ReceiveTx != "" {
						t.Fatal("incorrect receipt", d, err)
					}
				})
			}
			if r.Jetton != nil {
				proof := e
				proof.Wallet = e.SenderWallet
				if _, err := verifyTONDepositDelivery(r, match, proof); err == nil {
					t.Fatal("accepted wrong recipient token wallet")
				}
				if len(notification) == 0 {
					t.Fatal("missing archived Jetton notification")
				}
				proof = e
				proof.Transaction = notification
				if _, err := verifyTONDepositDelivery(r, match, proof); err == nil {
					t.Fatal("accepted a notification as token receipt")
				}
			}
		})
	}
}
