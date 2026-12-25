//go:build integration

package integration

import (
	"context"
	"slices"
	"strings"
	"testing"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/mr-tron/base58"
)

type treasuryProbe struct {
	t      *testing.T
	reads  int
	owner  string
	change func()
}

func (p *treasuryProbe) Catalog() []chainassets.Network {
	return []chainassets.Network{{ID: chainassets.SolanaDevnet, Family: chainassets.Solana, Enabled: true, Testnet: true,
		Assets: []chainassets.Asset{{ID: chainassets.SolanaDevnetSOL, Decimals: 9}, {ID: chainassets.SolanaDevnetUSDC, Decimals: 6}}}}
}
func (p *treasuryProbe) TreasuryBalances(_ context.Context, n string, owners []string) ([]chainassets.Result, error) {
	p.reads++
	if p.change != nil {
		p.change()
		p.change = nil
	}
	var out []chainassets.Result
	for i, owner := range owners {
		if slices.Contains(owners[:i], owner) {
			p.t.Fatal("duplicate balance query")
		}
		amount := "4000"
		if owner == p.owner {
			amount = "10.000000001"
		}
		out = append(out, chainassets.Result{Network: n, Address: owner, Items: []chainassets.Balance{
			{AssetID: chainassets.SolanaDevnetSOL, Quantity: amount, Status: chainassets.StatusOK},
			{AssetID: chainassets.SolanaDevnetUSDC, Status: chainassets.StatusUnavailable, ErrorCode: chainassets.ErrorUpstream},
		}})
	}
	return out, nil
}

func TestAdminTreasury(t *testing.T) {
	const name = "reserve_read"
	ctx, db, _, s, _ := settlementFixture(t, name, false)
	admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
	owner := func(i byte) string { return base58.Encode([]byte(strings.Repeat(string(i), 32))) }
	node := &treasuryProbe{t: t, owner: owner(1)}
	roles := []bo.TreasuryAddress{{Address: node.owner, Role: bo.WalletWithdrawal}, {Address: node.owner, Role: bo.WalletSettlement},
		{Address: owner(2), Role: bo.WalletCollection}}
	for i := 1; i <= bo.TreasuryPageSize+1; i++ {
		mustExec(t, db, "INSERT INTO chain_receive_address(network,owner,route) VALUES('solana-devnet',?,'single_use')", owner(byte(i)))
	}
	mustExec(t, db, `INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
       VALUES('solana-devnet','receipt',8,'sender','5000',REPEAT('a',64),'{}')`)
	mustExec(t, db, `INSERT INTO chain_transfer_event(transaction_id,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms)
        VALUES (1,0,'solana-devnet:sol','system','',9,'payer','payer',?,?,'3000000000')`, owner(6), owner(6))
	mustExec(t, db, `INSERT INTO solana_payout(request_key,sender,recipient,lamports,blockhash,last_valid_height,message_hash,state)
        VALUES('prepare',?,'recipient',2000000000,'block',123,REPEAT('b',64),'prepared')`, node.owner)
	read := func(page int64) bo.TreasuryReport {
		t.Helper()
		r, e := s.AdminTreasury(ctx, admin, chainassets.SolanaDevnet, page, roles, node)
		if e != nil || len(r.Assets) != 2 || r.RegisteredCount != 6 {
			t.Fatal("report", e, r)
		}
		return r
	}
	if _, e := s.AdminTreasury(ctx, bo.Actor{Realm: bo.Merchant, ID: 1}, chainassets.SolanaDevnet, 1, roles, node); e == nil || node.reads != 0 {
		t.Fatal("unauthorized balance lookup")
	}
	first, second := read(1), read(2)
	if !first.HasMore || second.HasMore || len(first.Wallets) != 5 || len(second.Wallets) != 3 || len(first.Wallets[0].Roles) != 3 {
		t.Fatal("wallet roster", first, second)
	}
	for _, r := range []bo.TreasuryReport{first, second} {
		a := r.Assets[0]
		if a.PayoutBalance != "10.000000001" || a.Pending.String() != "3" || a.Headroom != "5.000000001" || a.Reserved.String() != "2" || len(a.Issues) != 0 {
			t.Fatal("pooled or page-dependent balance", a)
		}
		if a := r.Assets[1]; a.PayoutBalance != "" || a.Headroom != "" || !slices.Contains(a.Issues, bo.TreasuryNoBalance) {
			t.Fatal("unavailable token treated as cash", a)
		}
	}
	mustExec(t, db, "UPDATE solana_payout SET state='signed',signature=REPEAT('s',80),recovery_state='review'")
	if a := read(1).Assets[0]; a.Headroom != "" || a.InFlight.String() != "2" || a.Reserved.String() != "2" {
		t.Fatal("unresolved signature", a)
	}
	node.change = func() {
		mustExec(t, db, "UPDATE solana_payout SET state='confirmed',recovery_state='confirmed',updated_at=UTC_TIMESTAMP(6)")
	}
	if a := read(1).Assets[0]; a.Headroom != "" || !slices.Contains(a.Issues, bo.TreasuryChanged) {
		t.Fatal("movement during RPC", a)
	}
	if a := read(1).Assets[0]; a.Headroom != "7.000000001" || !a.Reserved.IsZero() {
		t.Fatal("confirmed payment still reserved", a)
	}
}
