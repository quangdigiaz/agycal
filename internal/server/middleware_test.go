package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRedactTokenPaths_InviteRoutes(t *testing.T) {
	for _, tc := range []struct{ path, want string }{
		{"/v1/invites/test-token", "/v1/invites/[redacted]"},
		{"/v1/invites/test-token/claim", "/v1/invites/[redacted]"},
		{"/admin/invite/test-token", "/admin/invite/[redacted]"},
		{"/v1/invites", "/v1/invites"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			if got := redactTokenPaths(tc.path); got != tc.want {
				t.Errorf("redactTokenPaths(%q) = %q; want %q", tc.path, got, tc.want)
			}
		})
	}
}

// A panic value may be built from request-derived data (headers, bodies, secrets a
// handler was holding), so the log entry records only its TYPE plus the stack —
// never the value itself.
func TestRecover_logsPanicTypeNotValue(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	secretish := "panic: bearer token cno_leakedvalue"
	panicky := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(secretish) })
	h := Recover(logger, panicky)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}

	var entry map[string]any
	line := strings.TrimSpace(buf.String())
	if err := json.Unmarshal([]byte(line), &entry); err != nil {
		t.Fatalf("log entry is not JSON: %v\n%s", err, line)
	}
	if got := entry["panic_type"]; got != "string" {
		t.Errorf("panic_type field = %v, want the panic TYPE (\"string\"), not the value", got)
	}
	if strings.Contains(buf.String(), "cno_leakedvalue") {
		t.Error("log contains the panic value; only its type may be logged")
	}
	if _, ok := entry["stack"]; !ok {
		t.Error("log entry missing the stack field")
	}
}
