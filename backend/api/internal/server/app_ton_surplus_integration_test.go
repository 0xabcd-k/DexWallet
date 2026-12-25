//go:build integration

package server

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	tw "github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

func checkAppTONSurplusHTTP(t *testing.T, admin, token, idx string, origin *string, call orderHTTPCall, exec func(string, ...any) int64, read func(string) []types.AdminExceptionItem) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	addrW5, err := tw.AddressFromPubKey(pub, tw.ConfigV5R1Final{NetworkGlobalID: -3}, 0)
	if err != nil {
		t.Fatal(err)
	}
	wallet, collector, hash := addrW5.StringRaw(), "0:"+strings.Repeat("6", 64), strings.Repeat("a", 64)
	addr := exec("INSERT INTO chain_receive_address(network,owner,route) VALUES('ton-testnet',?,'single_use')", collector)
	exec(`INSERT INTO chain_receive_request(request_key,address_id,payment_reference,purpose,beneficiary_id,payer_owner,asset_id,amount_atoms,opens_at,expires_at)
 VALUES('ton-surplus',?,'','merchant_payment',1,?,'ton-testnet:ton','7000000',100,200)`, addr, wallet)
	body := cell.BeginCell().EndCell()
	raw := fmt.Sprintf(`{"parent":{"transactions":[{"account":"%s","in_msg":{"source":""}}]},"transaction":{"transactions":[{"now":144,"in_msg":{"message_content":{"hash":"%s","body":"%s"}}}]}}`, wallet, base64.StdEncoding.EncodeToString(body.Hash()), base64.StdEncoding.EncodeToString(body.ToBOC()))
	tx := exec(`INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
 VALUES('ton-testnet',?,8,?,'12345',REPEAT('e',64),?)`, hash, collector, raw)
	exec(`INSERT INTO chain_transfer_event(transaction_id,event_kind,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms)
 VALUES(?,'ton_incoming',0,'ton-testnet:ton','ton','',9,?,?,?,?,'12000000')`, tx, wallet, wallet, collector, collector)
	fetch := func() types.AdminExceptionItem {
		for _, r := range read("?scope=receipt") {
			if r.Signature == hash {
				return r
			}
		}
		t.Fatal("missing TON receipt")
		return types.AdminExceptionItem{}
	}
	row := fetch()
	if !row.CanAllocate || row.ExcessQuantity != "0.005" {
		t.Fatal(row)
	}
	url := "/v1/admin/exceptions/" + row.Idx
	call("POST", url+"/allocate", admin, types.MatchReceiptRequest{RequestIdx: row.RequestIdx, Signature: hash, Reason: "verified overpayment"}, 200, "OK")
	if !fetch().CanReviewReturn {
		t.Fatal("direct TON payment cannot be reviewed")
	}
	call("POST", url+"/review-return", admin, types.ReviewSurplusRequest{RequestIdx: row.RequestIdx, Signature: hash, Responsibility: "payer", Reason: "checked original wallet"}, 200, "OK")
	old := *origin
	defer func() { *origin = old }()
	const path = "/v1/user/ton-surplus-returns/"

	until := time.Now().Add(5 * time.Minute).Unix()
	proof := bo.TONSurplusAccess{Wallet: wallet, PublicKey: hex.EncodeToString(pub), Until: until}
	req := types.TonSurplusListRequest{Page: 1, Access: types.TonSurplusAccess{Wallet: wallet, PublicKey: proof.PublicKey, ReadUntil: until, ReadSignature: hex.EncodeToString(ed25519.Sign(key, []byte(proof.Message(idx))))}}
	*origin = ""
	call("POST", path+"list", token, req, 403, "PERMISSION_DENIED")
	*origin = httpapi.TestAppOrigin
	call("POST", path+"list", "", req, 401, "UNAUTHENTICATED")
	_, data := call("POST", path+"list", token, req, 200, "OK")
	const pairs = "/v1/user/ton-supplements/"
	query := types.TonSupplementListRequest{AssetId: chainassets.TONTestnetNative, Wallet: wallet, PublicKey: proof.PublicKey, ReadSignature: req.Access.ReadSignature, ReadUntil: until, Page: 1}
	call("POST", pairs+"list", token, query, 403, "PERMISSION_DENIED")
	query.ReadSignature = hex.EncodeToString(ed25519.Sign(key, []byte(bo.SupplementInquiry(idx, wallet, query.AssetId, until))))
	*origin = ""
	call("POST", pairs+"list", token, query, 403, "PERMISSION_DENIED")
	*origin = httpapi.TestAppOrigin
	_, receipts := call("POST", pairs+"list", token, query, 200, "OK")
	var paired types.TonSupplementListData
	if err = json.Unmarshal(receipts, &paired); err != nil || paired.Items == nil || len(paired.Items) != 0 {
		t.Fatal("unexpected TON pair", err)
	}
	call("POST", pairs+"confirm", token, types.TonSupplementConfirmRequest{RequestIdx: row.RequestIdx, ProposalIdx: strings.Repeat("c", 32), PublicKey: proof.PublicKey, WalletSignature: query.ReadSignature, SignedUntil: until}, 409, "CONFLICT")
	const shortPath = "/v1/user/ton-shortfalls/list"
	short := types.TonShortfallListRequest{AssetId: chainassets.TONTestnetNative, Wallet: wallet, PublicKey: proof.PublicKey, ReadUntil: until, ReadSignature: query.ReadSignature, Page: 1}
	*origin = ""
	call("POST", shortPath, token, short, 403, "PERMISSION_DENIED")
	*origin = httpapi.TestAppOrigin
	for _, asset := range []string{chainassets.TONTestnetNative, chainassets.TONDepositTestUSDT} {
		short.AssetId = asset
		call("POST", shortPath, token, short, 403, "PERMISSION_DENIED")
		short.ReadSignature = hex.EncodeToString(ed25519.Sign(key, []byte(bo.ShortfallInquiry(idx, wallet, asset, until))))
		_, response := call("POST", shortPath, token, short, 200, "OK")
		var gaps types.TonShortfallListData
		if err = json.Unmarshal(response, &gaps); err != nil || gaps.Items == nil || len(gaps.Items) != 0 {
			t.Fatal("unexpected TON shortfall", err)
		}
	}
	var list types.TonSurplusListData
	if e := json.Unmarshal(data, &list); e != nil || len(list.Items) != 1 || list.Items[0].EventIdx != row.Idx || list.Items[0].PendingNano != "5000000" || list.Items[0].State != "ready" || list.Items[0].AssetId != "ton-testnet:ton" {
		t.Fatal(list, e)
	}
	req.Access.AssetId = chainassets.TONDepositTestUSDT
	call("POST", path+"list", token, req, 403, "PERMISSION_DENIED")
	proof.Asset = req.Access.AssetId
	req.Access.ReadSignature = hex.EncodeToString(ed25519.Sign(key, []byte(proof.Message(idx))))
	_, data = call("POST", path+"list", token, req, 200, "OK")
	if e := json.Unmarshal(data, &list); e != nil || len(list.Items) != 0 {
		t.Fatal("native receipt shown for USDT", e)
	}
	req.Access.Wallet = collector
	call("POST", path+"list", token, req, 403, "PERMISSION_DENIED")
}
