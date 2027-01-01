//go:build integration

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/task"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Run only on request, inside the isolated product-session fixture. Serve the
// built user app and the actual HTTP handler on the same ephemeral loopback port.
func checkTaskBrowser(t *testing.T, s *shared.ServiceContext, api http.Handler) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	const channel = -50900
	var fixtures []task.Fixture
	login := func(id int64, name string) string {
		t.Helper()
		account, err := s.Users.ResolveOrCreateVerifiedTelegram(ctx, user.VerifiedTelegram{TelegramUserID: id, FirstName: name})
		if err != nil {
			t.Fatal(err)
		}
		if err = testRun.Record("redis", s.RedisKey("user", strconv.FormatInt(account.User.Id, 10))); err != nil {
			t.Fatal(err)
		}
		token, _, err := s.Tokens.Issue(account.User.Id, account.User.AuthVersion)
		if err != nil {
			t.Fatal(err)
		}
		fixtures = append(fixtures, task.Fixture{ChannelID: channel, TelegramUserID: id, Status: task.MemberRegular})
		return token
	}
	inviter, friend := login(50901, "Alice"), login(50902, "Bob")
	mock, err := task.NewMock(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	original := s.Tasks
	s.Tasks = task.NewWithRewards(sqlx.NewSqlConnFromDB(s.DB), mock, s.Tx, s.Accounts)
	defer func() { s.Tasks = original }()
	for _, sample := range []struct {
		title  string
		points int
	}{
		{"Welcome", 100}, {"Boost", 150}, {"Bonus", 250},
	} {
		_, err = s.DB.ExecContext(ctx, `INSERT INTO task_definition(kind,status,verification_mode,title,description,base_points,channel_id,starts_at,ends_at)
            VALUES('telegram_channel_follow','active','mock',?,'Browser sample',?,?,UTC_TIMESTAMP()-INTERVAL 1 HOUR,UTC_TIMESTAMP()+INTERVAL 1 HOUR)`,
			sample.title, sample.points, channel)
		if err != nil {
			t.Fatal(err)
		}
	}
	runUserBrowser(t, ctx, api, "task-invitation.mjs", map[string]string{"inviter": inviter, "friend": friend})
}

func runUserBrowser(t *testing.T, ctx context.Context, api http.Handler, script string, input map[string]string) {
	t.Helper()
	site := httptest.NewServer(userBrowserHandler(api))
	defer site.Close()
	runBrowserDriver(t, ctx, site.URL, script, input)
}

func userBrowserHandler(api http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/api/", http.StripPrefix("/api", api))
	mux.Handle("/", http.FileServer(http.Dir("../../../../frontend/apps/user/dist")))
	return mux
}

func runBrowserDriver(t *testing.T, ctx context.Context, origin, script string, input map[string]string) {
	t.Helper()
	input["origin"] = origin
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "node", "tests/integration/"+script)
	cmd.Dir = "../../../../frontend"
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
	if path := os.Getenv("PLAYWRIGHT_BROWSERS_PATH"); path != "" {
		cmd.Env = append(cmd.Env, "PLAYWRIGHT_BROWSERS_PATH="+path)
	}
	cmd.Stdin = bytes.NewReader(payload)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	t.Logf("%s", out)
}
