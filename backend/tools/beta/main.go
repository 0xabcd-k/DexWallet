// Command beta is packaged separately from the API. Its launcher is reachable
// only by the inner web server after HTTP Basic authentication.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/config"
	"github.com/0xabcd-k/DexWallet/backend/internal/beta"
	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/draw"
	"github.com/0xabcd-k/DexWallet/backend/logic/task"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/golang-migrate/migrate/v4"
	"github.com/shopspring/decimal"
	initdata "github.com/telegram-mini-apps/init-data-golang"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

var testers = map[string]int64{"beta1": 910000001, "beta2": 910000002}

func launch(key string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.Header.Get("X-Beta-Tester")
		id, ok := testers[name]
		if !ok || r.Method != http.MethodGet || r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		// This key belongs to the isolated simulator. Never accept an identity,
		// a redirect target, or any other launch field from the browser.
		now := time.Now()
		p := map[string]string{
			"user":     fmt.Sprintf(`{"id":%d,"first_name":"%s","language_code":"zh"}`, id, name),
			"query_id": rand.Text(), "signature": "beta",
		}
		values := url.Values{}
		for k, v := range p {
			values.Set(k, v)
		}
		values.Set("auth_date", strconv.FormatInt(now.Unix(), 10))
		values.Set("hash", initdata.Sign(p, key, now))
		params := url.Values{"tgWebAppData": {values.Encode()}, "tgWebAppVersion": {"8.0"}, "tgWebAppPlatform": {"web"}, "tgWebAppThemeParams": {"{}"}}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Location", "/wallet/app/#"+params.Encode())
		w.WriteHeader(http.StatusSeeOther)
	}
}

func migrateBeta() error {
	m, err := migration.OpenBeta(os.Getenv("MYSQL_PASSWORD"))
	if err != nil {
		return err
	}
	defer m.Close()
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return err
	}
	v, dirty, err := m.Version()
	if err != nil || dirty {
		return fmt.Errorf("beta migration: version=%d dirty=%t err=%v", v, dirty, err)
	}
	fmt.Printf("business version=%d dirty=false\n", v)
	return nil
}

func seed() error {
	cfg, err := config.Load("beta.yaml")
	if err != nil {
		return err
	}
	if cfg.Environment != beta.Environment {
		return errors.New("expected isolated beta configuration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s, err := svc.NewServiceContext(ctx, cfg)
	if err != nil {
		return err
	}
	defer s.Close()
	for name, telegram := range testers {
		u, err := s.Users.ResolveOrCreateVerifiedTelegram(ctx, user.VerifiedTelegram{TelegramUserID: telegram, FirstName: name})
		if err != nil {
			return err
		}
		err = s.Tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
			// One immutable posting per test identity, even if funds were spent.
			var exists int
			if err := tx.QueryRowCtx(ctx, &exists, "SELECT COUNT(*) FROM ledger_voucher WHERE business_type=? AND business_id=? AND action=?", account.BusinessDeposit, telegram, account.ActionPost); err != nil || exists > 0 {
				return err
			}
			amount := decimal.NewFromInt(20)
			_, err := s.Accounts.Post(ctx, tx, account.Posting{
				Source: account.Source{Type: account.BusinessDeposit, ID: telegram, Action: account.ActionPost},
				Entries: []account.Entry{account.Credit(u.User.Id, accounts.KindUSD, amount),
					{System: account.SystemUSDClearing, Side: account.SideDebit, Amount: amount}},
			})
			return err
		})
		if err != nil {
			return err
		}
	}
	const channel = -100910000001
	for _, title := range []string{"内测任务 · 首次体验", "内测任务 · 领取积分"} {
		_, err := s.DB.ExecContext(ctx, `INSERT INTO task_definition(kind,status,verification_mode,title,description,base_points,channel_id,starts_at,ends_at)
			SELECT ?,?,?,?,?,?,?,UTC_TIMESTAMP(),UTC_TIMESTAMP()+INTERVAL 90 DAY
			WHERE NOT EXISTS (SELECT 1 FROM task_definition WHERE channel_id=? AND title=?)`,
			task.KindTelegramChannelFollow, task.StatusActive, task.ModeMock, title, "模拟频道任务，无需关注真实频道。奖励仅用于内测。",
			task.ProThreshold-task.FirstProgress, channel, channel, title)
		if err != nil {
			return err
		}
	}
	var count int
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM draw_rule_version").Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		_, err = s.Draws.Publish(ctx, "beta_sample", draw.SampleRules())
	}
	return err
}

func run() error {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "migrate":
			return migrateBeta()
		case "seed":
			return seed()
		case "launch":
			key := os.Getenv("DEXWALLET_TELEGRAM_BOT_TOKEN")
			if !strings.HasPrefix(key, beta.SigningPrefix) || len(key) < 32 || strings.Contains(key, ":") {
				return errors.New("expected an isolated beta signing key")
			}
			server := &http.Server{Addr: ":8092", Handler: launch(key), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second}
			return server.ListenAndServe()
		}
	}
	return errors.New("expected migrate, seed or launch")
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
