package backoffice

import (
	"context"
	"math"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type treasuryPayout struct {
	ID         int64           `db:"id"`
	AssetID    string          `db:"asset_id"`
	Sender     string          `db:"sender"`
	RequestKey string          `db:"request_key"`
	State      string          `db:"state"`
	Atoms      decimal.Decimal `db:"atoms"`
	Changed    bool            `db:"changed"`
	Final      bool            `db:"terminal"`
}

// TON submission state remains submitted even after verified delivery.
// For the other rails, direct execution can set a terminal state before
// recovery runs. A review or an expired signature alone is never terminal.
func payoutQuery(table, atoms, scope, confirmed, failed string) string {
	final := `recovery_state IN ('` + chainsend.RecoveryConfirmed + `','` + chainsend.RecoveryFailed + `')`
	if confirmed != "" {
		final += ` OR state IN ('` + confirmed + `','` + failed + `')`
	}
	return `SELECT id,asset_id,sender,request_key,state,` + atoms + ` atoms, updated_at>=? changed, (` + final + `) terminal
      FROM ` + table + ` WHERE ` + scope + `id<=? AND (NOT (` + final + `) OR updated_at>=?) ORDER BY id DESC LIMIT ?`
}

var treasuryPayoutSQL = map[string]string{
	chainassets.SolanaDevnet: payoutQuery("solana_payout", `COALESCE(NULLIF(token_atoms,''),CAST(lamports AS CHAR))`, "", chainsend.SolanaConfirmed, chainsend.SolanaFailed),
	chainassets.BaseSepolia:  payoutQuery("base_payout", `COALESCE(NULLIF(token_atoms,''),wei_amount)`, "", chainsend.BaseConfirmed, chainsend.BaseFailed),
	chainassets.TRONNile:     payoutQuery("tron_payout", `COALESCE(NULLIF(token_atoms,''),CAST(sun AS CHAR))`, `network='`+chainassets.TRONNile+`' AND `, chainsend.TRONConfirmed, chainsend.TRONFailed),
	chainassets.TONTestnet:   payoutQuery("chain_send_intent", "amount_atoms", `network='`+chainassets.TONTestnet+`' AND `, "", ""),
}

func (b *treasuryBook) readObligations(ctx context.Context, tx sqlx.Session, started time.Time) error {
	const batch = 500
	cursor := int64(math.MaxInt64)
	for {
		var rows []treasuryPayout
		if err := tx.QueryRowsCtx(ctx, &rows, treasuryPayoutSQL[b.network.ID], started, cursor, started, batch); err != nil {
			return err
		}
		for _, p := range rows {
			b.addPayout(p)
			cursor = p.ID - 1
		}
		if len(rows) < batch {
			break
		}
	}
	cursor = math.MaxInt64
	const query = receiptReconciliationSelect + ` WHERE x.network=? AND e.id<=? ORDER BY e.id DESC LIMIT ?`
	for {
		var rows []receiptFacts
		if err := tx.QueryRowsCtx(ctx, &rows, query, b.network.ID, cursor, batch); err != nil {
			return err
		}
		for _, r := range rows {
			b.addReceipt(r)
			cursor = r.EventID - 1
		}
		if len(rows) < batch {
			return nil
		}
	}
}
