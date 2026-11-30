package sms

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// loopbackAllow lets tests point the webhook sender at httptest's 127.0.0.1 —
// the dial-time SSRF guard (netutil.SafeTransportAllowing) refuses private
// targets unless the operator allowlist says otherwise, exactly like
// WEBHOOK_ALLOWED_CIDRS in production.
var loopbackAllow = []*net.IPNet{
	{IP: net.ParseIP("127.0.0.0").To4(), Mask: net.CIDRMask(8, 32)},
}

func TestSegments(t *testing.T) {
	cases := []struct {
		body string
		want int
	}{
		{"", 0},
		{"hi", 1},
		{strings.Repeat("a", 160), 1},
		{strings.Repeat("a", 161), 2}, // GSM-7 concat: 153/segment
		{strings.Repeat("a", 306), 2},
		{strings.Repeat("a", 307), 3},
		{"Xin chào — meeting lúc 10h", 1}, // UCS-2, short
		{strings.Repeat("ă", 70), 1},      // UCS-2 single
		{strings.Repeat("ă", 71), 2},      // UCS-2 concat: 67/segment
	}
	for _, c := range cases {
		if got := Segments(c.body); got != c.want {
			t.Errorf("Segments(%d chars) = %d, want %d", len([]rune(c.body)), got, c.want)
		}
	}
}

func TestValidPhone(t *testing.T) {
	for _, ok := range []string{"+84912345678", "8491234567", "+14155552671"} {
		if !ValidPhone(ok) {
			t.Errorf("ValidPhone(%q) = false, want true", ok)
		}
	}
	for _, bad := range []string{"", "123", "abc-def", "+", "12345678901234567890", "phone: 123"} {
		if ValidPhone(bad) {
			t.Errorf("ValidPhone(%q) = true, want false", bad)
		}
	}
}

func TestEnabled(t *testing.T) {
	if (Config{}).Enabled() {
		t.Error("empty config should be disabled")
	}
	if !(Config{Provider: "log"}).Enabled() {
		t.Error("log provider should be enabled")
	}
	if (Config{Provider: "webhook"}).Enabled() {
		t.Error("webhook without URL should be disabled")
	}
	if !(Config{Provider: "twilio", TwilioSID: "s", TwilioToken: "t", TwilioFrom: "f"}).Enabled() {
		t.Error("complete twilio config should be enabled")
	}
}

func TestWebhookProvider(t *testing.T) {
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := New(Config{Provider: "webhook", WebhookURL: srv.URL}, slog.Default(), loopbackAllow)
	if err := s.Send(context.Background(), "+8491", "hello", "b1", "confirmation"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if got["to"] != "+8491" || got["booking_id"] != "b1" || got["kind"] != "confirmation" || got["body"] != "hello" {
		t.Errorf("webhook payload = %v", got)
	}
}

func TestWebhookProviderNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	s := New(Config{Provider: "webhook", WebhookURL: srv.URL}, slog.Default(), loopbackAllow)
	if err := s.Send(context.Background(), "+8491", "x", "b1", "reminder"); err == nil {
		t.Fatal("expected error on non-2xx")
	}
}

// roundTripFunc lets tests stub the Twilio transport — api.twilio.com is
// unreachable from tests, so the Sender's client is swapped after New.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// L13: provider error bodies were persisted verbatim (up to the 64KB read
// cap) into sms_log.error / jobs.last_error. The stored string must be
// truncated and stripped of control characters.
func TestTwilioErrorBodyTruncatedAndSanitized(t *testing.T) {
	huge := strings.Repeat("e", 70000) + "\x00\x01\x02\x1bTAIL"
	s := New(Config{Provider: "twilio", TwilioSID: "s", TwilioToken: "t", TwilioFrom: "f"},
		slog.Default(), loopbackAllow)
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Body:       io.NopCloser(strings.NewReader(huge)),
			Header:     make(http.Header),
		}, nil
	})}

	err := s.Send(context.Background(), "+15551234567", "hi", "b1", "confirmation")
	if err == nil {
		t.Fatal("expected error on twilio 400")
	}
	msg := err.Error()
	// 512-byte snippet + the "sms: twilio returned 400: " prefix (~26 chars).
	if len(msg) > 512+64 {
		t.Errorf("error length = %d; want bounded near 512", len(msg))
	}
	for _, r := range msg {
		if r < 0x20 || r == 0x7f {
			t.Fatalf("error contains control char %#U: %q", r, msg[:100])
		}
	}
	if strings.Contains(msg, "TAIL") {
		t.Error("error should be truncated before the tail marker")
	}
}
