package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/livekit"
)

// livekitRaceStub is a Twirp stub with a DYNAMIC participant store and room metadata (unlike
// twirpStub's canned list), so the record-start and host-handoff races can actually manifest:
// UpdateParticipant writes change what the next ListParticipants returns, and StopEgress can be
// made to fail.
type livekitRaceStub struct {
	mu        sync.Mutex
	server    *httptest.Server
	parts     map[string]string // identity -> metadata ("host"/"attendee")
	roomMeta  string            // last UpdateRoomMetadata body
	updates   []stubUpdate      // UpdateParticipant metadata writes, in order
	egressSeq int
	starts    int      // StartRoomCompositeEgress calls
	stops     []string // StopEgress egress ids
	stopErr   bool     // fail StopEgress
	startWait time.Duration
}

func newLivekitRaceStub(t *testing.T, parts map[string]string) *livekitRaceStub {
	t.Helper()
	s := &livekitRaceStub{parts: parts}
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "ListParticipants"):
			s.mu.Lock()
			var b strings.Builder
			b.WriteString(`{"participants":[`)
			first := true
			for id, md := range s.parts {
				if !first {
					b.WriteByte(',')
				}
				first = false
				fmt.Fprintf(&b, `{"identity":%q,"metadata":%q}`, id, md)
			}
			b.WriteString(`]}`)
			out := b.String()
			s.mu.Unlock()
			_, _ = w.Write([]byte(out))
		case strings.HasSuffix(r.URL.Path, "UpdateParticipant"):
			s.mu.Lock()
			identity, _ := body["identity"].(string)
			if metadata, ok := body["metadata"].(string); ok && metadata != "" {
				s.parts[identity] = metadata
				s.updates = append(s.updates, stubUpdate{Identity: identity, Metadata: metadata})
			}
			s.mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
		case strings.HasSuffix(r.URL.Path, "ListRooms"):
			s.mu.Lock()
			meta := s.roomMeta
			s.mu.Unlock()
			if meta == "" {
				_, _ = w.Write([]byte(`{"rooms":[]}`))
				return
			}
			b, _ := json.Marshal(map[string]any{"rooms": []any{map[string]any{"metadata": meta}}})
			_, _ = w.Write(b)
		case strings.HasSuffix(r.URL.Path, "UpdateRoomMetadata"):
			s.mu.Lock()
			s.roomMeta, _ = body["metadata"].(string)
			s.mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
		case strings.HasSuffix(r.URL.Path, "StartRoomCompositeEgress"):
			if s.startWait > 0 {
				time.Sleep(s.startWait)
			}
			s.mu.Lock()
			s.starts++
			id := fmt.Sprintf("eg-%d", s.starts)
			s.mu.Unlock()
			b, _ := json.Marshal(map[string]any{"egress_id": id})
			_, _ = w.Write(b)
		case strings.HasSuffix(r.URL.Path, "StopEgress"):
			s.mu.Lock()
			if eg, _ := body["egress_id"].(string); eg != "" {
				s.stops = append(s.stops, eg)
			}
			fail := s.stopErr
			s.mu.Unlock()
			if fail {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"msg":"egress unreachable"}`))
				return
			}
			_, _ = w.Write([]byte(`{}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(s.server.Close)
	return s
}

func (s *livekitRaceStub) client() *livekit.Client {
	return livekit.New(s.server.URL, "key", "secret", [32]byte{1, 2, 3})
}

// enableRecording turns on the admin flag and points storage at a fake bucket.
func enableRecording(t *testing.T, h *Handler) {
	t.Helper()
	t.Setenv("LITESTREAM_REPLICA_URL", "s3://bucket/backups")
	t.Setenv("LITESTREAM_ACCESS_KEY_ID", "ak")
	t.Setenv("LITESTREAM_SECRET_ACCESS_KEY", "sk")
	if _, err := h.db.Exec(`UPDATE server_settings SET recordings_enabled = 1 WHERE id = 1`); err != nil {
		t.Fatalf("enable recordings: %v", err)
	}
}

func hostRoomToken(t *testing.T, h *Handler, room string) string {
	t.Helper()
	return h.getLiveKit().SignRoomToken(room, "host", time.Now().Add(time.Hour))
}

// TestRecordStart_Concurrent: N parallel record/start calls must produce exactly ONE egress and
// ONE active row — the check+start+insert is serialized per room. Without the lock every caller
// passes the "no active recording" check before the first insert lands, so all N start egress.
func TestRecordStart_Concurrent(t *testing.T) {
	const room = "booking-b1"
	stub := newLivekitRaceStub(t, map[string]string{"me": "host"})
	stub.startWait = 40 * time.Millisecond // widen the check→insert window so the race is reliable

	h := newLiveKitTestHandler(t, false)
	h.SetLiveKit(stub.client())
	enableRecording(t, h)
	tok := hostRoomToken(t, h, room)

	const n = 8
	var wg sync.WaitGroup
	codes := make([]int, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/v1/livekit/record/start",
				strings.NewReader(`{"t":"`+tok+`"}`))
			rec := httptest.NewRecorder()
			h.RecordStart(rec, req)
			codes[i] = rec.Code
		}(i)
	}
	wg.Wait()

	for i, c := range codes {
		if c != http.StatusOK && c != http.StatusConflict {
			t.Errorf("request %d: status = %d; want 200 (idempotent) or 409", i, c)
		}
	}
	stub.mu.Lock()
	starts := stub.starts
	stub.mu.Unlock()
	if starts != 1 {
		t.Errorf("StartRoomCompositeEgress calls = %d; want exactly 1", starts)
	}
	var active int
	if err := h.db.QueryRow(
		`SELECT COUNT(*) FROM recordings WHERE room = ? AND status = 'active'`, room).Scan(&active); err != nil {
		t.Fatalf("count active recordings: %v", err)
	}
	if active != 1 {
		t.Errorf("active recording rows = %d; want exactly 1", active)
	}
}

// TestRecordStop_EgressFailure: when StopEgress fails the handler must NOT mark the row complete
// or clear the recording banner — the capture is still running. It returns an error and leaves
// the row 'active' so a retry (or the egress webhook) can find it.
func TestRecordStop_EgressFailure(t *testing.T) {
	const room = "booking-b1"
	stub := newLivekitRaceStub(t, map[string]string{"me": "host"})
	stub.roomMeta = `{"recording":true}`
	stub.stopErr = true

	h := newLiveKitTestHandler(t, false)
	h.SetLiveKit(stub.client())
	tok := hostRoomToken(t, h, room)
	if _, err := h.db.Exec(`
		INSERT INTO recordings (id, booking_id, room, egress_id, status, object_key, created_at, updated_at)
		VALUES ('r1','b1',?,'eg-1','active','recordings/booking-b1/x.mp4',datetime('now'),datetime('now'))`, room); err != nil {
		t.Fatalf("seed recording: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/livekit/record/stop",
		strings.NewReader(`{"t":"`+tok+`"}`))
	rec := httptest.NewRecorder()
	h.RecordStop(rec, req)

	if rec.Code == http.StatusOK {
		t.Fatalf("status = 200; want an error — StopEgress failed and the capture is still running")
	}
	var status string
	if err := h.db.QueryRow(`SELECT status FROM recordings WHERE id = 'r1'`).Scan(&status); err != nil {
		t.Fatalf("read recording: %v", err)
	}
	if status != "active" {
		t.Errorf("recording status = %q; want still 'active' after a failed stop", status)
	}
	stub.mu.Lock()
	meta := stub.roomMeta
	stub.mu.Unlock()
	if !strings.Contains(meta, `"recording":true`) {
		t.Errorf("room metadata = %s; the recording banner must stay on while capture continues", meta)
	}
}

// TestReassignHost_ConcurrentNoZeroHost: two concurrent reassigns (targets B and C) must never
// leave the room with zero hosts — serialize authorize+promote+demote per room so the second
// handoff sees the first's result.
func TestReassignHost_ConcurrentNoZeroHost(t *testing.T) {
	const room = "booking-b1"
	stub := newLivekitRaceStub(t, map[string]string{
		"old-host": "host", "b": "attendee", "c": "attendee",
	})

	h := newLiveKitTestHandler(t, false)
	h.SetLiveKit(stub.client())
	tok := hostRoomToken(t, h, room)

	var wg sync.WaitGroup
	for _, target := range []string{"b", "c"} {
		wg.Add(1)
		go func(target string) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/v1/livekit/room/reassign-host",
				strings.NewReader(`{"t":"`+tok+`","identity":"`+target+`"}`))
			rec := httptest.NewRecorder()
			h.ReassignHost(rec, req)
			if rec.Code != http.StatusNoContent {
				t.Errorf("reassign %s: status = %d; want 204 — %s", target, rec.Code, rec.Body.String())
			}
		}(target)
	}
	wg.Wait()

	stub.mu.Lock()
	defer stub.mu.Unlock()
	if stub.parts["b"] != "host" && stub.parts["c"] != "host" {
		t.Errorf("zero hosts after concurrent reassigns: participants = %v, updates = %v", stub.parts, stub.updates)
	}
}
