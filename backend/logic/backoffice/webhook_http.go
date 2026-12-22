package backoffice

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
)

const (
	WebhookPaid        = "payment.paid"
	WebhookRefunded    = "payment.refunded"
	WebhookTest        = "webhook.test"
	webhookTimeout     = 5 * time.Second
	outcomeAccepted    = "accepted"
	outcomeHTTP        = "http_error"
	outcomeAck         = "bad_ack"
	outcomeTimeout     = "timeout"
	outcomeUnreachable = "unreachable"
	outcomeUnknown     = "unknown"
	outcomeChanged     = "endpoint_changed"
)

type webhookSender struct {
	key                          ed25519.PrivateKey
	publicKey, audience, testURL string
	client                       *http.Client
}

var webhookHost = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)+[A-Za-z]{2,63}$`)

func (w *webhookSender) validEndpoint(raw string) bool {
	if raw == "" || len(raw) > 512 || strings.ContainsAny(raw, "?#\\") {
		return false
	}
	if raw == w.testURL {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Host == u.Hostname() && webhookHost.MatchString(u.Host) && u.String() == raw
}

// Check the address used by the dial, including after DNS changes. Do not
// allow proxies or redirects to choose another destination.
var excludedNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}
var globalIPv6 = netip.MustParsePrefix("2000::/3")

func publicReceiver(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is6() && !globalIPv6.Contains(ip) {
		return false
	}
	for _, prefix := range excludedNetworks {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func newWebhookSender(c Config, namespace string, local bool) (*webhookSender, error) {
	seed, err := base64.StdEncoding.DecodeString(c.WebhookSeed)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("merchant webhook requires a base64 encoded 32-byte Ed25519 seed")
	}
	key := ed25519.NewKeyFromSeed(seed)
	clear(seed)
	der, err := x509.MarshalPKIXPublicKey(key.Public())
	if err != nil {
		return nil, err
	}
	w := &webhookSender{key: key, publicKey: base64.StdEncoding.EncodeToString(der), audience: namespace + ":merchant_webhook", testURL: c.WebhookTestURL}
	var testHost string
	if w.testURL != "" {
		u, e := url.Parse(w.testURL)
		if !local || e != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || strings.ContainsAny(w.testURL, "?#\\") {
			return nil, errors.New("webhook test URL must be an explicit local development HTTP receiver")
		}
		testHost = u.Host
	}
	transport := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 8192,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			var dialer net.Dialer
			if addr == testHost {
				return dialer.DialContext(ctx, network, addr)
			}
			host, port, err := net.SplitHostPort(addr)
			if err != nil || port != "443" {
				return nil, errors.New("invalid webhook port")
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if !publicReceiver(ip) {
					return nil, errors.New("non-public webhook destination")
				}
			}
			for _, ip := range ips {
				conn, e := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if e == nil {
					return conn, nil
				}
				err = e
			}
			return nil, fmt.Errorf("no reachable webhook address for %s: %v", host, err)
		}}
	w.client = &http.Client{Transport: transport, Timeout: webhookTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return w, nil
}

func WebhookType(orderNo string, refund bool) string {
	if refund {
		return WebhookRefunded
	}
	if orderNo != "" {
		return WebhookPaid
	}
	return WebhookTest
}

type WebhookMessage struct {
	Audience    string `json:"audience"`
	MerchantIdx string `json:"merchantIdx"`
	EventIdx    string `json:"eventIdx"`
	Type        string `json:"type"`
	Version     int64  `json:"version"`
	CreatedAt   int64  `json:"createdAt"`
	OrderIdx    string `json:"orderIdx,omitempty"`
	OrderNo     string `json:"orderNo,omitempty"`
	PaymentIdx  string `json:"paymentIdx,omitempty"`
	Amount      string `json:"amount,omitempty"`
	Unit        string `json:"unit,omitempty"`
	RefundIdx   string `json:"refundIdx,omitempty"`
}

func (s *Service) webhookMessage(d *model.MerchantDelivery) (WebhookMessage, error) {
	msg := WebhookMessage{Type: WebhookType(d.OrderNo, d.RefundId.Valid || d.SolRefundId.Valid || d.TonRefundId.Valid || d.BaseRefundId.Valid), Version: d.EventVersion, CreatedAt: d.CreatedAt.UnixMilli()}
	// Administrators can inspect an existing event even when signing is off.
	if s.webhook != nil {
		msg.Audience = s.webhook.audience
	}
	var err error
	if msg.MerchantIdx, err = s.Idx(MerchantProfile, d.MerchantId); err != nil {
		return msg, err
	}
	if msg.EventIdx, err = s.Idx(DeliveryRealm, d.Id); err != nil {
		return msg, err
	}
	if d.OrderId.Valid {
		msg.OrderNo, msg.Amount, msg.Unit = d.OrderNo, d.AmountUsd.StringFixed(2), "USD"
		if msg.OrderIdx, err = s.Idx(OrderRealm, d.OrderId.Int64); err != nil {
			return msg, err
		}
		msg.PaymentIdx, err = s.Idx(PaymentRealm, d.OrderId.Int64)
		if err == nil && d.TonRefundId.Valid {
			msg.RefundIdx, err = s.Idx(TONRefundRealm, d.TonRefundId.Int64)
		}
		if err == nil && d.BaseRefundId.Valid {
			msg.RefundIdx, err = s.Idx(BaseRefundRealm, d.BaseRefundId.Int64)
		}
		if err == nil && d.SolRefundId.Valid {
			msg.RefundIdx, err = s.Idx(SolRefundRealm, d.SolRefundId.Int64)
		}
		if err == nil && d.RefundId.Valid {
			msg.RefundIdx, err = s.Idx(RefundRealm, d.RefundId.Int64)
		}
	}
	return msg, err
}

func (w *webhookSender) deliver(ctx context.Context, target string, msg WebhookMessage) (string, int, error) {
	if !w.validEndpoint(target) {
		return outcomeChanged, 0, nil
	}
	body, err := json.Marshal(msg)
	if err != nil {
		return outcomeUnreachable, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return outcomeUnreachable, 0, err
	}
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	sig := ed25519.Sign(w.key, append([]byte(stamp+"\n"), body...))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("DexWallet-Timestamp", stamp)
	req.Header.Set("DexWallet-Signature", base64.StdEncoding.EncodeToString(sig))
	resp, err := w.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return outcomeTimeout, 0, err
		}
		return outcomeUnreachable, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return outcomeHTTP, resp.StatusCode, nil
	}
	const maxAck = 4096
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAck+1))
	var ack struct {
		EventIdx string `json:"eventIdx"`
	}
	if err != nil || len(data) > maxAck || json.Unmarshal(data, &ack) != nil || ack.EventIdx != msg.EventIdx {
		return outcomeAck, resp.StatusCode, err
	}
	return outcomeAccepted, resp.StatusCode, nil
}
