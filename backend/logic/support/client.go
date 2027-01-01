// Package support connects authenticated wallet users to Echo's project API.
package support

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
)

const (
	Customer         = "customer"
	Agent            = "agent"
	ReplyEvent       = "message.replied"
	MaxContent       = 4000
	maxResponseBytes = 2 << 20 // Up to 60 messages, including JSON escaping.
)

type Config struct {
	URL           string
	ProjectIdx    string
	APIKey        string
	WebhookSecret string
}

func (c Config) Enabled() bool { return c.URL != "" }
func (c Config) Check() error {
	if c == (Config{}) {
		return nil
	}
	u, err := url.Parse(c.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()))) {
		return errors.New("support URL requires HTTPS or loopback HTTP")
	}
	if !regexp.MustCompile("^[a-zA-Z0-9_-]{1,32}$").MatchString(c.ProjectIdx) {
		return errors.New("invalid support project idx")
	}
	if len(c.APIKey) < 24 || len(c.WebhookSecret) < 24 || c.APIKey == c.WebhookSecret || strings.ContainsAny(c.APIKey+c.WebhookSecret, " \r\n\t") {
		return errors.New("support requires distinct API and webhook keys of at least 24 characters")
	}
	return nil
}

func (c Config) Verify(raw []byte, signature string) bool {
	if !c.Enabled() || c.WebhookSecret == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(c.WebhookSecret))
	mac.Write(raw)
	return hmac.Equal([]byte(signature), []byte("sha256="+hex.EncodeToString(mac.Sum(nil))))
}

type Message struct {
	Idx       int64  `json:"idx"`
	Sender    string `json:"sender"`
	Content   string `json:"content"`
	CreatedAt int64  `json:"created_at"`
}
type History struct {
	Messages []Message `json:"messages"`
	More     bool      `json:"more"`
	Resolved bool      `json:"resolved"`
}
type incoming struct {
	UserIdx    string `json:"user_idx"`
	Name       string `json:"user_name"`
	MessageIdx string `json:"message_idx"`
	Content    string `json:"content"`
}

func ValidContent(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= MaxContent
}
func (m Message) valid() bool {
	return m.Idx > 0 && (m.Sender == Customer || m.Sender == Agent) && m.CreatedAt > 0 && ValidContent(m.Content)
}

var errNoConversation = errors.New("support conversation has not started")
var client = &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func unavailable(err error) error { return apperror.New(apperror.ServiceUnavailable, err) }

func (c Config) History(ctx context.Context, userIdx string, before int64) (History, error) {
	if before < 0 {
		return History{}, apperror.New(apperror.InvalidArgument, nil)
	}
	q := url.Values{"user_idx": {userIdx}}
	if before > 0 {
		q.Set("before", strconv.FormatInt(before, 10))
	}
	var page History
	err := c.request(ctx, http.MethodGet, "?"+q.Encode(), nil, &page)
	if errors.Is(err, errNoConversation) {
		return History{Messages: []Message{}}, nil
	}
	if err != nil {
		return History{}, err
	}
	if page.Messages == nil || page.More && len(page.Messages) == 0 {
		return History{}, unavailable(errors.New("invalid support history"))
	}
	var last int64
	for _, m := range page.Messages {
		if !m.valid() || m.Idx <= last || (before > 0 && m.Idx >= before) {
			return History{}, unavailable(errors.New("invalid support history item"))
		}
		last = m.Idx
	}
	return page, nil
}

func (c Config) Send(ctx context.Context, userIdx, name, key, text string) (Message, error) {
	if !ValidContent(text) || key == "" || len(key) > 128 || strings.TrimSpace(key) != key {
		return Message{}, apperror.New(apperror.InvalidArgument, nil)
	}
	raw, err := json.Marshal(incoming{userIdx, name, key, text})
	if err != nil {
		return Message{}, err
	}
	var m Message
	if err = c.request(ctx, http.MethodPost, "", raw, &m); err != nil {
		return Message{}, err
	}
	if !m.valid() || m.Sender != Customer || m.Content != text {
		return Message{}, unavailable(errors.New("invalid support receipt"))
	}
	return m, nil
}

func (c Config) request(ctx context.Context, method, query string, body []byte, out any) error {
	if !c.Enabled() {
		return unavailable(errors.New("support not configured"))
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.URL, "/")+"/api/v1/messages"+query, bytes.NewReader(body))
	if err != nil {
		return unavailable(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		return unavailable(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return unavailable(err)
	}
	if len(raw) > maxResponseBytes {
		return unavailable(errors.New("support response too large"))
	}
	if res.StatusCode != http.StatusOK {
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &failure)
		if method == http.MethodGet && res.StatusCode == http.StatusNotFound && failure.Error == "not_found" {
			// Echo creates the conversation on the first incoming message.
			return errNoConversation
		}
		if res.StatusCode == http.StatusConflict && failure.Error == "message_conflict" {
			return apperror.New(apperror.Conflict, nil)
		}
		return unavailable(fmt.Errorf("support %s HTTP %d", method, res.StatusCode))
	}
	if err = json.Unmarshal(raw, out); err != nil {
		return unavailable(fmt.Errorf("support response: %w", err))
	}
	return nil
}
