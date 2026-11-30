package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/livekit"
)

// twirpStub records RoomService calls in order and answers the two methods the
// host-handoff path needs.
type twirpStub struct {
	mu        sync.Mutex
	updates   []stubUpdate // UpdateParticipant calls, in order
	server    *httptest.Server
	listParts string // canned ListParticipants JSON body
}

type stubUpdate struct {
	Identity string
	Metadata string
}

func newTwirpStub(t *testing.T, participantsJSON string) *twirpStub {
	t.Helper()
	s := &twirpStub{listParts: participantsJSON}
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch {
		case strings.HasSuffix(r.URL.Path, "ListParticipants"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(s.listParts))
		case strings.HasSuffix(r.URL.Path, "UpdateParticipant"):
			s.mu.Lock()
			identity, _ := body["identity"].(string)
			metadata, _ := body["metadata"].(string)
			if metadata != "" { // grant updates (permission) carry no metadata — ignore
				s.updates = append(s.updates, stubUpdate{Identity: identity, Metadata: metadata})
			}
			s.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(s.server.Close)
	return s
}

func (s *twirpStub) client() *livekit.Client {
	return livekit.New(s.server.URL, "key", "secret", [32]byte{1, 2, 3})
}

// TestHostHandoff_PromoteBeforeDemote: ReassignHost must promote the target BEFORE
// demoting the prior host, and must never demote the just-promoted identity — a
// concurrent host action mid-handoff can then at worst leave two hosts briefly,
// never zero hosts or a demoted-only room.
func TestHostHandoff_PromoteBeforeDemote(t *testing.T) {
	stub := newTwirpStub(t, `{"participants":[
		{"identity":"old-host","metadata":"host"},
		{"identity":"new-host","metadata":"attendee"},
		{"identity":"guest","metadata":"attendee"}]}`)

	h := newLiveKitTestHandler(t, false)
	h.SetLiveKit(stub.client())
	lk := h.getLiveKit()
	tok := lk.SignRoomToken("booking-b1", "host", time.Now().Add(time.Hour))

	req := httptest.NewRequest(http.MethodPost, "/v1/livekit/room/reassign-host",
		strings.NewReader(`{"t":"`+tok+`","identity":"new-host"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ReassignHost(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d; want 204 — body: %s", rec.Code, rec.Body.String())
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if len(stub.updates) != 2 {
		t.Fatalf("UpdateParticipant calls = %v; want exactly 2 (promote, demote)", stub.updates)
	}
	if stub.updates[0] != (stubUpdate{Identity: "new-host", Metadata: "host"}) {
		t.Errorf("first call = %+v; want promote new-host to host BEFORE any demote", stub.updates[0])
	}
	if stub.updates[1] != (stubUpdate{Identity: "old-host", Metadata: "attendee"}) {
		t.Errorf("second call = %+v; want demote old-host to attendee", stub.updates[1])
	}
}

// TestHostHandoff_ReclaimSelf: reclaiming host (target = self, already host) must not
// demote itself — the except-identity guard keeps the single host intact.
func TestHostHandoff_ReclaimSelf(t *testing.T) {
	stub := newTwirpStub(t, `{"participants":[
		{"identity":"me","metadata":"host"},
		{"identity":"other","metadata":"host"}]}`)

	h := newLiveKitTestHandler(t, false)
	h.SetLiveKit(stub.client())
	lk := h.getLiveKit()
	tok := lk.SignRoomToken("booking-b1", "host", time.Now().Add(time.Hour))

	req := httptest.NewRequest(http.MethodPost, "/v1/livekit/room/reassign-host",
		strings.NewReader(`{"t":"`+tok+`","identity":"me"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ReassignHost(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d; want 204 — body: %s", rec.Code, rec.Body.String())
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	for _, u := range stub.updates {
		if u.Identity == "me" && u.Metadata == "attendee" {
			t.Errorf("reassigned host demoted itself: %v", stub.updates)
		}
	}
}
