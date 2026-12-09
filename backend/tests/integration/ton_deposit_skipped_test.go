//go:build integration

package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
)

// Model an ignored send with the archived order's signed external body and
// its observed W5 data hash after the sequence advanced. The skipped action
// and platform loss are constructed for this test, not an on-chain failure.
func checkSkippedDeposit(t *testing.T, db *sql.DB, proof tonDepositProof, relay chainassets.TONDepositRelay, worker *deposit.TonExecution, history *tonDepositHistory, ledger *account.Service, nextDataHash string) {
	t.Helper()
	ctx := context.Background()
	var page struct {
		Transactions []map[string]any `json:"transactions"`
	}
	if err := json.Unmarshal(proof.Evidence.Dispatch, &page); err != nil {
		t.Fatal(err)
	}
	tx := page.Transactions[0]
	before := tx["account_state_before"].(map[string]any)
	opening, err := strconv.ParseInt(before["balance"].(string), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	const fee int64 = 410000
	desc := tx["description"].(map[string]any)
	storage, err := strconv.ParseInt(desc["storage_ph"].(map[string]any)["storage_fees_collected"].(string), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	modelSkippedRelay(tx, opening-fee, fee, nextDataHash)
	dispatch, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	ref := tx["block_ref"].(map[string]any)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/getMasterchainInfo":
			w.Write(proof.Evidence.Masterchain)
		case "/api/v3/transactionsByMessage":
			if r.URL.Query().Get("body_hash") != relay.DispatchHash || r.URL.Query().Get("direction") != "in" {
				t.Error("incorrect signed dispatch lookup")
			}
			w.Write(dispatch)
		case "/api/v3/blocks":
			query := r.URL.Query()
			if query.Get("workchain") != "0" || query.Get("shard") != ref["shard"] || query.Get("seqno") != strconv.FormatInt(int64(ref["seqno"].(float64)), 10) {
				t.Error("incorrect shard block lookup")
			}
			w.Write(proof.Evidence.Block)
		default:
			t.Error("unexpected TON request", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	node, err := chainassets.New(chainassets.Config{Timeout: time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: srv.URL, APIKey: "local-test", TestUSDTContract: chainassets.TONDepositTestMaster}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	var evidence chainassets.TONEvidence
	if relay.Jetton != nil {
		evidence, err = node.ReadTONJettonDepositEvidence(ctx, relay)
	} else {
		evidence, err = node.ReadTONDepositEvidence(ctx, relay.DispatchHash)
	}
	if err != nil {
		t.Fatal(err)
	}
	verify := func(e chainassets.TONEvidence) error {
		if relay.Jetton != nil {
			_, _, _, err := chainreceipt.VerifyTONJettonDeposit(e, relay)
			return err
		}
		_, _, err := chainreceipt.VerifyTONDeposit(e, relay)
		return err
	}
	var skipped *chainreceipt.TONDepositDispatchNotSent
	if err = verify(evidence); !errors.As(err, &skipped) || skipped.FeeNano != fee || skipped.PlatformStorageNano != storage {
		t.Fatal("missing skipped send evidence", err)
	}
	for _, closing := range []int64{relay.RelayAttachedNano - 1, relay.RelayAttachedNano} {
		e := evidence
		modelSkippedRelay(tx, closing, fee, nextDataHash)
		e.Dispatch, _ = json.Marshal(page)
		err := verify(e)
		if !errors.As(err, &skipped) || skipped.PlatformShortfall != (closing < relay.RelayAttachedNano) {
			t.Fatal("incorrect signed attachment shortfall", closing, err)
		}
	}
	for _, change := range []string{"incomplete block", "downstream receipt", "seqno unchanged", "balance mismatch", "emulation", "missing action count"} {
		t.Run(change, func(t *testing.T) {
			e := evidence
			switch change {
			case "incomplete block":
				e.Block = nil
			case "downstream receipt":
				e.Transaction = proof.Evidence.Dispatch
			default:
				var modified struct {
					Transactions []map[string]any `json:"transactions"`
				}
				if err := json.Unmarshal(e.Dispatch, &modified); err != nil {
					t.Fatal(err)
				}
				row := modified.Transactions[0]
				switch change {
				case "seqno unchanged":
					row["account_state_after"].(map[string]any)["data_hash"] = before["data_hash"]
				case "balance mismatch":
					row["total_fees"] = "1"
				case "emulation":
					row["emulated"] = true
				case "missing action count":
					delete(row["description"].(map[string]any)["action"].(map[string]any), "skipped_actions")
				}
				e.Dispatch, _ = json.Marshal(modified)
			}
			if err := verify(e); err == nil || errors.As(err, &skipped) {
				t.Fatal("accepted incomplete or conflicting evidence", err)
			}
		})
	}

	// An older failure flag has no saved cost. Conflicting success must be
	// investigated, while verified skipped-send evidence can fill in its cost.
	if relay.Jetton != nil {
		mustExec(t, db, "UPDATE ton_deposit_order SET state='review',execution_failed=1 WHERE quote_idx=?", proof.Quote.QuoteIdx)
		row, err := worker.Step(ctx, proof.Quote.QuoteIdx, deposit.TonBudget{}, nil)
		if err == nil || row.ReceiveHash.Valid || row.CreditVoucherId.Valid || row.ActualFeeNano.Valid {
			t.Fatal("overwrote legacy failure", row, err)
		}
	}
	history.evidence = evidence
	for range 2 {
		row, err := worker.Step(ctx, proof.Quote.QuoteIdx, deposit.TonBudget{}, nil)
		if err != nil || row.State != deposit.TonReview || row.ExecutionFailed != 1 || !row.ActualFeeNano.Valid || row.ActualFeeNano.Int64 != fee || !row.PlatformStorageNano.Valid || row.PlatformStorageNano.Int64 != storage || row.ReceiveHash.Valid || row.CreditedUsd.Valid || row.CreditVoucherId.Valid {
			t.Fatal("incorrect failed relay accounting", row, err)
		}
		history.evidence = proof.Evidence
	}
	for _, id := range []int64{1, 2} {
		page, err := ledger.Entries(ctx, id, accounts.KindUSD, 0, 2)
		if err != nil || len(page.Entries) != 0 {
			t.Fatal("unexpected USD entry", id, page, err)
		}
	}
}

// Preserve the signed inbound body and block; replace the original success
// with a modeled final skipped send and its matching wallet balance change.
func modelSkippedRelay(tx map[string]any, closing, fee int64, nextDataHash string) {
	before := tx["account_state_before"].(map[string]any)
	after := tx["account_state_after"].(map[string]any)
	before["balance"] = strconv.FormatInt(closing+fee, 10)
	desc := tx["description"].(map[string]any)
	action := desc["action"].(map[string]any)
	tx["out_msgs"], tx["total_fees"] = []any{}, strconv.FormatInt(fee, 10)
	action["skipped_actions"], action["msgs_created"] = 1, 0
	delete(action, "total_fwd_fees")
	delete(action, "total_action_fees")
	action["tot_msg_size"] = map[string]string{"cells": "0", "bits": "0"}
	after["balance"], after["account_status"] = strconv.FormatInt(closing, 10), "active"
	after["data_hash"], after["code_hash"] = nextDataHash, before["code_hash"]
}
