// Package sms sends text messages through a configurable provider: log (dev),
// a generic webhook gateway (n8n/ZNS/etc), or Twilio's HTTP API. Billing is
// measured in segments like the carrier does, so the worker can enforce a
// daily segment cap.
package sms

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/calnode/calnode/internal/netutil"
)

// Config is the SMS slice of server_settings (migration 00079). Provider ” or
// unrecognised means "off" — callers should check Enabled first.
type Config struct {
	Provider    string // "log" | "webhook" | "twilio"
	WebhookURL  string
	TwilioSID   string
	TwilioToken string
	TwilioFrom  string
}

// Enabled reports whether a real provider is configured well enough to send.
func (c Config) Enabled() bool {
	switch c.Provider {
	case "log":
		return true
	case "webhook":
		return c.WebhookURL != ""
	case "twilio":
		return c.TwilioSID != "" && c.TwilioToken != "" && c.TwilioFrom != ""
	}
	return false
}

// ValidPhone reports whether s looks like a callable number: optional leading
// '+', then 7-15 digits. Anything else is skipped rather than sent.
func ValidPhone(s string) bool {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "+")
	if len(s) < 7 || len(s) > 15 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// NormalizePhone reduces a phone number to digits only, so "+1 (555) 123-4567"
// and "+15551234567" key the same recipient for the per-phone cooldown.
func NormalizePhone(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// errBodyMax is the cap on provider error text kept in sms_log.error and
// jobs.last_error — a provider can return tens of KB of HTML for one failure.
const errBodyMax = 512

// errBodySnippet bounds and sanitizes a provider error body before it is
// stored: truncated to errBodyMax bytes (on a UTF-8 boundary) and stripped of
// control characters so a hostile response cannot smuggle terminal escapes or
// NULs into the log tables.
func errBodySnippet(b []byte) string {
	s := string(b)
	if len(s) > errBodyMax {
		s = s[:errBodyMax]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	var out strings.Builder
	out.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

// gsm7 is the set of characters a single SMS segment can carry at 7 bits.
// Everything outside forces UCS-2 encoding with shorter segments.
func isGSM7(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	return strings.ContainsRune(" @£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !\"#¤%&'()*+,-./:;<=>?¡ÄÖÑÜ§¿äöñüà^{}\\[~]|€", r)
}

// Segments returns the billed segment count for body, the way carriers count:
// 160 chars per GSM-7 segment (153 when concatenated), 70/67 for UCS-2.
func Segments(body string) int {
	n := utf8.RuneCountInString(body)
	if n == 0 {
		return 0
	}
	gsm := true
	for _, r := range body {
		if !isGSM7(r) {
			gsm = false
			break
		}
	}
	single, multi := 160, 153
	if !gsm {
		single, multi = 70, 67
	}
	if n <= single {
		return 1
	}
	return (n + multi - 1) / multi
}

// Sender delivers one message. body is already rendered; Send returns the
// billed segment count on success.
type Sender struct {
	cfg    Config
	client *http.Client
	logger *slog.Logger
}

// New builds a Sender. The webhook URL is operator-configured, so the dial path
// resolves-and-checks every target through netutil.SafeTransportAllowing — the
// same SSRF guard webhook delivery uses — meaning a URL that re-resolves to a
// private address after being saved is still refused at send time. allowed is
// the operator's WEBHOOK_ALLOWED_CIDRS exception list (nil = strict).
func New(cfg Config, logger *slog.Logger, allowed []*net.IPNet) *Sender {
	return &Sender{
		cfg: cfg,
		client: &http.Client{
			Timeout:   15 * time.Second,
			Transport: netutil.SafeTransportAllowing(logger, "sms: webhook SSRF block", allowed),
		},
		logger: logger,
	}
}

// Send delivers the message via the configured provider.
func (s *Sender) Send(ctx context.Context, to, body, bookingID, kind string) error {
	switch s.cfg.Provider {
	case "log":
		s.logger.Info("sms (log provider)", "to", to, "kind", kind, "booking_id", bookingID, "body", body)
		return nil
	case "webhook":
		return s.sendWebhook(ctx, to, body, bookingID, kind)
	case "twilio":
		return s.sendTwilio(ctx, to, body)
	default:
		return fmt.Errorf("sms: provider %q not configured", s.cfg.Provider)
	}
}

func (s *Sender) sendWebhook(ctx context.Context, to, body, bookingID, kind string) error {
	payload, _ := json.Marshal(map[string]string{
		"to": to, "body": body, "booking_id": bookingID, "kind": kind,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.WebhookURL,
		bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("sms: webhook returned %d", resp.StatusCode)
	}
	return nil
}

func (s *Sender) sendTwilio(ctx context.Context, to, body string) error {
	endpoint := fmt.Sprintf("https://api.twilio.com/2010-04-01/Accounts/%s/Messages.json", s.cfg.TwilioSID)
	form := url.Values{"To": {to}, "From": {s.cfg.TwilioFrom}, "Body": {body}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint,
		strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.SetBasicAuth(s.cfg.TwilioSID, s.cfg.TwilioToken)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("sms: twilio returned %d: %s", resp.StatusCode, errBodySnippet(respBody))
	}
	return nil
}
