//go:build integration

package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/ethereum/go-ethereum/accounts"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
)

func checkAppBaseSurplusHTTP(t *testing.T, svc *shared.ServiceContext, admin, token, idx string, origin *string, call orderHTTPCall, exec func(string, ...any) int64, read func(string) []types.AdminExceptionItem) {
	t.Helper()
	key, e := crypto.GenerateKey()
	if e != nil {
		t.Fatal(e)
	}
	wallet := strings.ToLower(crypto.PubkeyToAddress(key.PublicKey).Hex())
	const collector = "0xa59c992aa84657df4ebff6f04e11a1632f6db1fa"
	hash := common.HexToHash("0x999").Hex()
	addr := exec("INSERT INTO chain_receive_address(network,owner,route) VALUES('base-sepolia',?,'single_use')", collector)
	exec(`INSERT INTO chain_receive_request(request_key,address_id,payment_reference,purpose,beneficiary_id,payer_owner,asset_id,amount_atoms,opens_at,expires_at)
 VALUES('eth-surplus',?,'','merchant_payment',1,?,'base-sepolia:eth','100000000000000000',100,200)`, addr, wallet)
	tx := exec(`INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
 VALUES('base-sepolia',?,8,?,'12345',REPEAT('e',64),'{"Block":{"timestamp":"0x90"}}')`, hash, wallet)
	exec(`INSERT INTO chain_transfer_event(transaction_id,event_kind,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms)
 VALUES(?,'evm_value',0,'base-sepolia:eth','evm','',18,?,?,?,?,'100000000000000001')`, tx, wallet, wallet, collector, collector)
	fetch := func() types.AdminExceptionItem {
		for _, r := range read("?scope=receipt") {
			if r.Signature == hash {
				return r
			}
		}
		t.Fatal("missing Base receipt")
		return types.AdminExceptionItem{}
	}
	row := fetch()
	if !row.CanAllocate || row.ExcessQuantity != "0.000000000000000001" {
		t.Fatal(row)
	}
	url := "/v1/admin/exceptions/" + row.Idx
	call("POST", url+"/allocate", admin, types.MatchReceiptRequest{RequestIdx: row.RequestIdx, Signature: hash, Reason: "verified overpayment"}, 200, "OK")
	if !fetch().CanReviewReturn {
		t.Fatal("direct ETH payment cannot be reviewed")
	}
	call("POST", url+"/review-return", admin, types.ReviewSurplusRequest{RequestIdx: row.RequestIdx, Signature: hash, Responsibility: "payer", Reason: "checked original wallet"}, 200, "OK")
	old := *origin
	defer func() { *origin = old }()
	const path = "/v1/user/base-surplus-returns/"
	until := time.Now().Add(5 * time.Minute).Unix()
	proof := bo.BaseSurplusAccess{Wallet: wallet, Until: until}
	sig, e := crypto.Sign(accounts.TextHash([]byte(proof.Message(idx))), key)
	if e != nil {
		t.Fatal(e)
	}
	sig[64] += 27
	req := types.BaseSurplusListRequest{Page: 1, Access: types.BaseSurplusAccess{Wallet: wallet, ReadUntil: until, ReadSignature: "invalid"}}
	*origin = ""
	call("POST", path+"list", token, req, 403, "PERMISSION_DENIED")
	*origin = httpapi.TestAppOrigin
	call("POST", path+"list", "", req, 401, "UNAUTHENTICATED")
	call("POST", path+"list", token, req, 403, "PERMISSION_DENIED")
	req.Access.ReadSignature = hexutil.Encode(sig)
	_, data := call("POST", path+"list", token, req, 200, "OK")
	const shortPath = "/v1/user/base-shortfalls/"
	short := types.BaseShortfallListRequest{AssetId: chainassets.BaseSepoliaETH, Wallet: wallet, ReadUntil: until, ReadSignature: req.Access.ReadSignature, Page: 1}
	for _, asset := range []string{chainassets.BaseSepoliaETH, baseusdc.AssetID} {
		short.AssetId = asset
		call("POST", shortPath+"list", token, short, 403, "PERMISSION_DENIED")
		sig, e := crypto.Sign(accounts.TextHash([]byte(bo.ShortfallInquiry(idx, wallet, asset, until))), key)
		if e != nil {
			t.Fatal(e)
		}
		sig[64] += 27
		short.ReadSignature = hexutil.Encode(sig)
		*origin = ""
		call("POST", shortPath+"list", token, short, 403, "PERMISSION_DENIED")
		*origin = httpapi.TestAppOrigin
		call("POST", shortPath+"list", token, short, 200, "OK")
	}
	review := types.ReviewBaseShortfallRequest{RequestIdx: row.RequestIdx, Signature: hash, Responsibility: "payer", Reason: "an overpayment cannot be topped up"}
	call("POST", url+"/review-base-shortfall", token, review, 401, "UNAUTHENTICATED")
	call("POST", url+"/review-base-shortfall", admin, review, 409, "CONFLICT")
	// An existing refund proof does not grant access to a merchant payment pair.
	const pairs = "/v1/user/base-supplements/"
	query := types.BaseSupplementListRequest{AssetId: chainassets.BaseSepoliaETH, Wallet: wallet, ReadUntil: until, ReadSignature: req.Access.ReadSignature, Page: 1}
	call("POST", pairs+"list", token, query, 403, "PERMISSION_DENIED")
	pairProof, err := crypto.Sign(accounts.TextHash([]byte(bo.SupplementInquiry(idx, wallet, query.AssetId, until))), key)
	if err != nil {
		t.Fatal(err)
	}
	pairProof[64] += 27
	query.ReadSignature = hexutil.Encode(pairProof)
	*origin = ""
	call("POST", pairs+"list", token, query, 403, "PERMISSION_DENIED")
	*origin = httpapi.TestAppOrigin
	_, pairsRaw := call("POST", pairs+"list", token, query, 200, "OK")
	var pairsList types.BaseSupplementListData
	if err = json.Unmarshal(pairsRaw, &pairsList); err != nil || pairsList.Items == nil || len(pairsList.Items) != 0 {
		t.Fatal(pairsList, err)
	}
	call("POST", pairs+"confirm", token, types.BaseSupplementConfirmRequest{RequestIdx: row.RequestIdx, ProposalIdx: strings.Repeat("b", 32), WalletSignature: query.ReadSignature, SignedUntil: until}, 409, "CONFLICT")

	var list types.BaseSurplusListData
	if e = json.Unmarshal(data, &list); e != nil || len(list.Items) != 1 || list.Items[0].EventIdx != row.Idx || list.Items[0].PendingWei != "1" || list.Items[0].State != "ready" {
		t.Fatal(list, e)
	}

	// A signed proof grants access to this quote, but a one-wei excess cannot cover gas.
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string
			Params []json.RawMessage
		}
		if e := json.NewDecoder(r.Body).Decode(&req); e != nil {
			t.Error(e)
			return
		}
		var out any
		switch req.Method {
		case "eth_chainId":
			out = "0x14a34"
		case "eth_getBlockByNumber":
			out = map[string]any{"number": "0x50", "timestamp": hexutil.EncodeUint64(uint64(time.Now().Unix())), "hash": common.HexToHash("0x99").Hex(), "baseFeePerGas": "0x20"}
		case "eth_getCode":
			out = "0x"
		case "eth_getBalance":
			out = "0xde0b6b3a7640000"
		case "eth_feeHistory":
			out = map[string]any{"oldestBlock": "0x50", "baseFeePerGas": []string{"0x20", "0x20"}, "reward": [][]string{{"0x1"}}}
		case "eth_estimateGas":
			out = "0x5208"
		case "eth_getTransactionCount":
			out = "0x0"
		case "eth_call":
			var args map[string]string
			if err := json.Unmarshal(req.Params[0], &args); err != nil {
				t.Error(err)
				return
			}
			out = "0x"
			if strings.EqualFold(args["to"], baseusdc.SepoliaContract) {
				out = common.HexToHash("0x1").Hex()
			} else if strings.EqualFold(args["to"], chainassets.BaseGasPriceOracle) {
				out = common.Hash{}.Hex()
			}
		default:
			t.Error("unexpected Base method", req.Method)
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": out})
	}))
	defer rpc.Close()
	now := time.Now().Unix()
	pool := &chainassets.BaseDepositFeeConfig{FeePayer: collector, Recipient: collector}
	chain, e := chainassets.New(chainassets.Config{Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: rpc.URL}}, DepositQuotes: &chainassets.DepositQuoteConfig{
		Version: "base-surplus-http", AsOf: now - 10, ValidUntil: now + 600, BaseETHExecutionWindow: time.Minute, BaseETH: pool,
		BaseUSDCExecutionWindow: time.Minute, BaseUSDC: pool, Assets: []chainassets.DepositQuoteRate{
			{AssetID: chainassets.BaseSepoliaETH, USDPerCoin: "2000", EstimatedGas: "0"},
			{AssetID: baseusdc.AssetID, USDPerCoin: "0.98", EstimatedGas: "0"},
		},
	}}, solTestLimit{})
	if e != nil {
		t.Fatal(e)
	}
	defer chain.Close()
	previous := svc.ChainAssets
	svc.ChainAssets = chain
	defer func() { svc.ChainAssets = previous }()
	call("POST", path+"quote", token, types.BaseSurplusQuoteRequest{EventIdx: row.Idx, Access: req.Access}, 422, "INSUFFICIENT_BALANCE")
	if fetch().LiabilityQuantity != "0.000000000000000001" {
		t.Fatal("one wei was lost")
	}

	// Two logs in one transaction have distinct merchant requests. Reviewing
	// one event cannot grant permission to refund the other one.
	*origin = old
	hash = common.HexToHash("0x995").Hex()
	contract := strings.ToLower(baseusdc.SepoliaContract)
	receivers := []string{common.HexToAddress("0x11").Hex(), common.HexToAddress("0x12").Hex()}
	var logs []map[string]any
	for i, receiver := range receivers {
		logs = append(logs, map[string]any{
			"address": contract, "logIndex": hexutil.EncodeUint64(uint64(2 + i)), "transactionHash": hash,
			"topics": []string{chainreceipt.ERC20TransferTopic, common.HexToHash(wallet).Hex(), common.HexToHash(receiver).Hex()}, "data": common.HexToHash("0x249f0").Hex(),
		})
	}
	evidence, e := json.Marshal(map[string]any{"Block": map[string]string{"timestamp": "0x90"}, "Receipt": map[string]any{"transactionHash": hash, "logs": logs}})
	if e != nil {
		t.Fatal(e)
	}
	tx = exec(`INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
 VALUES('base-sepolia',?,9,?,'1500',REPEAT('f',64),?)`, hash, wallet, string(evidence))
	for i, receiver := range receivers {
		addr = exec("INSERT INTO chain_receive_address(network,owner,route) VALUES('base-sepolia',?,'single_use')", receiver)
		exec(`INSERT INTO chain_receive_request(request_key,address_id,payment_reference,purpose,beneficiary_id,payer_owner,asset_id,amount_atoms,opens_at,expires_at)
 VALUES(?,?,'','merchant_payment',1,?,?,'100000',100,200)`, "usdc-surplus-"+receiver, addr, wallet, baseusdc.AssetID)
		exec(`INSERT INTO chain_transfer_event(transaction_id,event_kind,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms)
 VALUES(?,'evm_log',?,?,?,?,6,?,?,?,?,'150000')`, tx, 2+i, baseusdc.AssetID, contract, contract, wallet, wallet, receiver, receiver)
	}
	for _, r := range read("?scope=receipt") {
		if r.Signature != hash {
			continue
		}
		url = "/v1/admin/exceptions/" + r.Idx
		call("POST", url+"/allocate", admin, types.MatchReceiptRequest{RequestIdx: r.RequestIdx, Signature: hash, Reason: "checked USDC log"}, 200, "OK")
		if r.Position == 2 {
			call("POST", url+"/review-return", admin, types.ReviewSurplusRequest{RequestIdx: r.RequestIdx, Signature: hash, Responsibility: "payer", Reason: "original USDC sender"}, 200, "OK")
		}
	}
	*origin = httpapi.TestAppOrigin
	req.Access.AssetId = baseusdc.AssetID
	call("POST", path+"list", token, req, 403, "PERMISSION_DENIED")
	proof.Asset = baseusdc.AssetID
	sig, e = crypto.Sign(accounts.TextHash([]byte(proof.Message(idx))), key)
	if e != nil {
		t.Fatal(e)
	}
	sig[64] += 27
	req.Access.ReadSignature = hexutil.Encode(sig)
	_, data = call("POST", path+"list", token, req, 200, "OK")
	list = types.BaseSurplusListData{}
	if e = json.Unmarshal(data, &list); e != nil || len(list.Items) != 2 {
		t.Fatal(list, e)
	}
	for _, item := range list.Items {
		if item.LogIndex == 3 && item.State == "review" {
			continue
		}
		if item.LogIndex != 2 || item.State != "ready" || item.ExcessAtoms != "50000" || item.ExcessWei != "" || item.Contract != contract {
			t.Fatal("wrong USDC event", item)
		}
		_, data = call("POST", path+"quote", token, types.BaseSurplusQuoteRequest{EventIdx: item.EventIdx, Access: req.Access}, 200, "OK")
		var q types.BaseSurplusItem
		if e = json.Unmarshal(data, &q); e != nil || q.LogIndex != 2 || q.BudgetAtoms != "0" || q.NetAtoms != "50000" || q.EthUsd != "2000" || q.UsdcUsd != "0.98" {
			t.Fatal("fractional fee rounded up", q, e)
		}
	}
}
