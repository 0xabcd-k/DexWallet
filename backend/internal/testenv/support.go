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
	binary     string
	addr       string
	dsn        string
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
	e := &Echo{
		Config: cfg, AgentToken: rand.Text(), File: filepath.Join(r.Dir, "support.json"),
		binary: binary, addr: addr, dsn: dsn,
	}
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
	if err := e.Start(ctx); err != nil {
		return nil, errors.Join(err, e.Close())
	}
	return e, nil
}

// Start reuses the same port, keys and database when a recovery test restarts Echo.
func (e *Echo) Start(ctx context.Context) error {
	if e.cmd != nil {
		return errors.New("Echo is already running")
	}
	cmd := exec.CommandContext(ctx, e.binary, "-config", e.File)
	cmd.Env = []string{"SUPPORT_MYSQL_DSN=" + e.dsn, "SUPPORT_ADDR=" + e.addr}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	e.cmd = cmd
	deadline := time.Now().Add(8 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", e.addr, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			return nil
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			return errors.Join(fmt.Errorf("Echo did not start: %w", err), e.Stop())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (e *Echo) Stop() error {
	if e.cmd == nil {
		return nil
	}
	_ = e.cmd.Process.Signal(os.Interrupt)
	err := e.cmd.Wait()
	e.cmd = nil
	return err
}

func (e *Echo) Close() error {
	return errors.Join(e.Stop(), os.Remove(e.File))
}
