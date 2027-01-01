//go:build integration

package testenv

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/support"
)

// Echo is private to one demo or browser test. A new wallet database can reuse
// user numbers, so it must never inherit an earlier demo's conversations.
type Echo struct {
	Config     support.Config
	AgentToken string
	File       string
	cmd        *exec.Cmd
}

func (r *Run) StartEcho(ctx context.Context, binary, callback string) (*Echo, error) {
	_, dsn, db, err := r.NewDatabase(ctx, "support")
	if err != nil {
		return nil, err
	}
	db.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	addr := listener.Addr().String()
	listener.Close()
	cfg := support.Config{URL: "http://" + addr, ProjectIdx: "dexwallet", APIKey: rand.Text(), WebhookSecret: rand.Text()}
	e := &Echo{Config: cfg, AgentToken: rand.Text(), File: filepath.Join(r.Dir, "support.json")}
	body, err := json.Marshal(map[string]any{
		"agent_token": e.AgentToken, "projects": []map[string]string{{
			"idx": cfg.ProjectIdx, "name": "DexWallet", "api_key": cfg.APIKey,
			"webhook_url": callback, "webhook_secret": cfg.WebhookSecret,
		}},
	})
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(e.File, body, 0600); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, binary, "-config", e.File)
	cmd.Env = []string{"SUPPORT_MYSQL_DSN=" + dsn, "SUPPORT_ADDR=" + addr}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		os.Remove(e.File)
		return nil, err
	}
	e.cmd = cmd
	deadline := time.Now().Add(8 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			return e, nil
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			return nil, errors.Join(fmt.Errorf("Echo did not start: %w", err), e.Close())
		}
		time.Sleep(50 * time.Millisecond)
	}
}
func (e *Echo) Close() error {
	_ = e.cmd.Process.Signal(os.Interrupt)
	return errors.Join(e.cmd.Wait(), os.Remove(e.File))
}
