//go:build integration

package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/event"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/auth"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	recoverySenderTelegramID = 53001
	transferPhaseEnv         = "DEXWALLET_TEST_TRANSFER_PHASE"
	transferOwnerEnv         = "DEXWALLET_TEST_TRANSFER_OWNER"
	beforeCommit             = "before_commit"
	afterCommit              = "after_commit"
	recovered                = "recovered"
	exitBeforeCommit         = 81
	exitAfterCommit          = 82
)

// Only the isolated child replaces the transfer transaction boundary. Exit
// without defers so the uncommitted transaction loses its MySQL connection.
type interruptedTransfer struct {
	tx    transfer.Transactor
	phase string
}

func (x interruptedTransfer) TransactCtx(ctx context.Context, fn func(context.Context, sqlx.Session) error) error {
	var lines int
	err := x.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		if err := fn(ctx, tx); err != nil {
			return err
		}
		// The policy preview also opens a transaction. Wait until this payer's
		// order, posting and outbox event are all visible in the same session.
		if err := tx.QueryRowCtx(ctx, &lines, `SELECT COUNT(*) FROM transfer_order o
			JOIN telegram_identity t ON t.user_id=o.sender_id
			JOIN ledger_entry e ON e.voucher_id=o.voucher_id
			JOIN event_outbox m ON m.business_id=o.id AND m.kind=? AND m.version=?
			WHERE t.telegram_user_id=?`, event.TransferCompleted, event.TransferVersion, recoverySenderTelegramID); err != nil {
			return err
		}
		if lines == 2 && x.phase == beforeCommit {
			os.Exit(exitBeforeCommit)
		}
		return nil
	})
	if err == nil && lines == 2 && x.phase == afterCommit {
		os.Exit(exitAfterCommit)
	}
	return err
}

func TestTransferAPIWorker(t *testing.T) {
	phase := os.Getenv(transferPhaseEnv)
	if phase == "" {
		t.Skip("only run by TransferRecoveryBrowser")
	}
	owner, err := testenv.LoadRun(os.Getenv(transferOwnerEnv))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := testenv.ValidateDSN(os.Getenv("DEXWALLET_MYSQL_DSN"), "migration")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBName != owner.Name("database", "session_http") || !slices.Contains(owner.Resources, testenv.Resource{Kind: "database", Name: cfg.DBName}) {
		t.Fatal("expected the parent's isolated session database")
	}
	// ExtraFiles starts at descriptor 3. No child allocates a new public port.
	socket := os.NewFile(3, "transfer-browser")
	listener, err := net.FileListener(socket)
	if err != nil {
		t.Fatal(err)
	}
	socket.Close()
	defer listener.Close()
	s, _, _ := sessionTestService(t, owner)
	if phase != recovered {
		s.Transfers = transfer.New(sqlx.NewSqlConnFromDB(s.DB), interruptedTransfer{s.Tx, phase}, s.Accounts)
	}
	server := &http.Server{Handler: userBrowserHandler(sessionTestHandler(t, s))}
	// A reused, abruptly closed HTTP/1 connection can trigger a transparent
	// re-delivery. Use fresh sockets to observe each crash independently.
	server.SetKeepAlivesEnabled(phase == recovered)
	t.Fatal(server.Serve(listener))
}

// Keep the same origin across crashes so both browsers retain their own
// credentials and pending requests. Only a child process ever accepts traffic.
func startTransferAPI(t *testing.T, ctx context.Context) string {
	t.Helper()
	worker, err := testenv.NewRun()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	file, err := listener.File()
	listener.Close()
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	t.Cleanup(func() {
		stop()
		<-done
		file.Close()
		if err := testenv.Recover(worker.Dir); err != nil {
			t.Error(err)
		}
	})
	go func() {
		defer close(done)
		for _, step := range []struct {
			phase string
			exit  int
		}{
			{beforeCommit, exitBeforeCommit}, {afterCommit, exitAfterCommit}, {recovered, 0},
		} {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTransferAPIWorker$")
			cmd.Env = append(os.Environ(), "DEXWALLET_TEST_RUN_DIR="+worker.Dir, transferOwnerEnv+"="+testRun.Dir, transferPhaseEnv+"="+step.phase)
			cmd.ExtraFiles = []*os.File{file}
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			err := cmd.Run()
			if ctx.Err() != nil {
				return
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != step.exit {
				t.Errorf("unexpected transfer API exit at %s: %v", step.phase, err)
				return
			}
			t.Logf("API process exited at %s, starting fresh service", step.phase)
		}
	}()
	return "http://" + listener.Addr().String()
}

func checkTransferRecoveryBrowser(t *testing.T, s *shared.ServiceContext, proofs *auth.Proofs) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	ids, idx := prepareTransferUsers(t, ctx, s, recoverySenderTelegramID)
	input := map[string]string{
		"first": signedMiniAppLaunch(t, proofs, recoverySenderTelegramID, 1), "second": signedMiniAppLaunch(t, proofs, recoverySenderTelegramID, 2),
		"sender": idx[0], "recipientA": idx[1], "recipientB": idx[2],
	}
	runBrowserDriver(t, ctx, startTransferAPI(t, ctx), "transfer-recovery.mjs", input)
	checkRecoveredTransfers(t, s, ids)
}

// Both recovery scenarios start with $20 and pay $5, then $10.
func prepareTransferUsers(t *testing.T, ctx context.Context, s *shared.ServiceContext, telegramID int64) ([3]int64, [3]string) {
	t.Helper()
	var ids [3]int64
	var idx [3]string
	for i := range ids {
		u, err := s.Users.ResolveOrCreateVerifiedTelegram(ctx, user.VerifiedTelegram{TelegramUserID: telegramID + int64(i), FirstName: "Test User"})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = u.User.Id
		idx[i], err = s.UserIdx.Encode(ids[i])
		if err != nil {
			t.Fatal(err)
		}
		if err := testRun.Record("redis", s.RedisKey("user", strconv.FormatInt(ids[i], 10))); err != nil {
			t.Fatal(err)
		}
	}
	err := s.Tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		amount := decimal.NewFromInt(20)
		_, err := s.Accounts.Post(ctx, tx, account.Posting{
			Source: account.Source{Type: account.BusinessDeposit, ID: telegramID, Action: account.ActionPost},
			Entries: []account.Entry{account.Credit(ids[0], accounts.KindUSD, amount),
				{System: account.SystemUSDClearing, Side: account.SideDebit, Amount: amount}},
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return ids, idx
}

func checkRecoveredTransfers(t *testing.T, s *shared.ServiceContext, ids [3]int64) {
	t.Helper()
	var orders, vouchers, events, lines, debits, credits int
	var winner int64
	err := s.DB.QueryRowContext(t.Context(), `SELECT COUNT(DISTINCT o.id),COUNT(DISTINCT v.id),COUNT(DISTINCT m.id),COUNT(e.id),
		COUNT(CASE WHEN a.user_id=o.sender_id AND e.side=?
			AND ((o.amount=5 AND e.balance_after=15) OR (o.amount=10 AND e.balance_after=5)) THEN 1 END),
		COUNT(CASE WHEN a.user_id=o.recipient_id AND e.side=? THEN 1 END),
		MAX(CASE WHEN o.amount=10 THEN o.recipient_id ELSE 0 END)
		FROM transfer_order o
		LEFT JOIN ledger_voucher v ON v.id=o.voucher_id AND v.business_type=? AND v.business_id=o.id AND v.action=?
		LEFT JOIN event_outbox m ON m.business_id=o.id AND m.kind=? AND m.version=?
		LEFT JOIN ledger_entry e ON e.voucher_id=v.id
		LEFT JOIN user_account a ON a.id=e.account_id AND a.kind=? AND e.balance_part=? AND e.unit=? AND e.amount=o.amount
		WHERE o.sender_id=?`, account.SideDebit, account.SideCredit, account.BusinessTransfer, account.ActionPost,
		event.TransferCompleted, event.TransferVersion, accounts.KindUSD, accounts.BalanceAvailable, accounts.UnitUSD, ids[0]).Scan(
		&orders, &vouchers, &events, &lines, &debits, &credits, &winner)
	if err != nil {
		t.Fatal(err)
	}
	if orders != 2 || vouchers != 2 || events != 2 || lines != 4 || debits != 2 || credits != 2 {
		t.Fatalf("orders=%d vouchers=%d events=%d lines=%d debits=%d credits=%d", orders, vouchers, events, lines, debits, credits)
	}
	// The losing recipient may never have received a posting. Read through
	// the account service so an uncreated account has its usual zero balance.
	var expected [3]string
	switch winner {
	case ids[1]:
		expected = [3]string{"5.00", "15.00", "0.00"}
	case ids[2]:
		expected = [3]string{"5.00", "5.00", "10.00"}
	default:
		t.Fatalf("unexpected recipient of $10.00: %d", winner)
	}
	for i, id := range ids {
		balances, err := s.Accounts.List(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		usd := slices.IndexFunc(balances, func(b account.Balance) bool { return b.Kind == accounts.KindUSD })
		if usd < 0 || balances[usd].Balance != expected[i] || balances[usd].HeldBalance != "0.00" {
			t.Fatalf("user %d: expected $%s with no holds, got %+v", id, expected[i], balances)
		}
	}
	t.Log("Two transfers, two balanced vouchers, two outbox events. Sender $5.00, recipients $15.00 combined, no holds.")
}
