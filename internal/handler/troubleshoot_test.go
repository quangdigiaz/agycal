package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func troubleshoot(t *testing.T, h interface {
	RequireAuth(http.HandlerFunc) http.HandlerFunc
	TroubleshootSlots(http.ResponseWriter, *http.Request)
}, apiKey, slug, date string) (int, map[string]any) {
	t.Helper()
	req := authReq(http.MethodGet, "/v1/event-types/"+slug+"/troubleshoot?date="+date+"&tz=UTC", "", apiKey)
	req.SetPathValue("slug", slug)
	rec := httptest.NewRecorder()
	h.RequireAuth(h.TroubleshootSlots)(rec, req)
	var resp map[string]any
	json.Unmarshal(rec.Body.Bytes(), &resp)
	return rec.Code, resp
}

// troubleshootDate returns the YYYY-MM-DD of the next weekday wd at least
// minDays out — far enough to clear any default min-notice. Reuses
// reminder_test.go's nextWeekday.
func troubleshootDate(wd time.Weekday, minDays int) string {
	return nextWeekday(time.Now().UTC().AddDate(0, 0, minDays), wd).Format("2006-01-02")
}

// TestTroubleshoot_perHostDisclosure covers legacy/shared host lists as well as
// the member-owned event type injection boundary.
func TestTroubleshoot_perHostDisclosure(t *testing.T) {
	h, database, adminKey, _ := setupWorkspaceWithDB(t)
	seedRoleUser(t, database, "et-owner", "et-owner@example.com", 0, 0, "cno_etowner")
	seedRoleUser(t, database, "victim", "victim@example.com", 0, 0, "cno_victim")
	seedRoleUser(t, database, "watcher", "watcher@example.com", 0, 0, "cno_watcher")
	slug, etID := seedEventTypeHTTP(t, h, "cno_etowner")
	seedFullAvailabilityDB(t, database, "victim")
	date := troubleshootDate(time.Monday, 7)
	// Admin assignment also models host rows that predate the new add gate.
	body := `{"hosts":[{"user_id":"et-owner","role":"required"},{"user_id":"victim","role":"required"}]}`
	if rec := putHosts(t, h, slug, adminKey, body); rec.Code != http.StatusOK {
		t.Fatalf("admin hosts: %d %s", rec.Code, rec.Body.String())
	}
	mustExec(t, database, `INSERT INTO event_type_watchers (event_type_id,user_id) VALUES (?, 'watcher')`, etID)
	createBookingViaHTTP(t, h, slug, date+"T10:00:00Z")
	mustExec(t, database, `UPDATE event_types SET limit_per_day=10,limit_per_member=1 WHERE id=?`, etID)
	for _, tc := range []struct {
		name, key, own string
		admin          bool
	}{
		{"owner", "cno_etowner", "et-owner", false},
		{"assigned-host", "cno_victim", "victim", false},
		{"watcher", "cno_watcher", "", false},
		{"admin", adminKey, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, resp := troubleshoot(t, h, tc.key, slug, date)
			if code != http.StatusOK {
				t.Fatalf("troubleshoot: %d %v", code, resp)
			}
			if _, ok := resp["slots"].([]any); !ok {
				t.Fatal("aggregate slots missing")
			}
			for _, raw := range resp["hosts"].([]any) {
				host := raw.(map[string]any)
				privileged := tc.admin || host["id"] == tc.own
				for _, field := range []string{"weekly_rules", "work_windows", "busy"} {
					items, ok := host[field].([]any)
					if !ok || (privileged && len(items) == 0) || (!privileged && len(items) != 0) {
						t.Errorf("host %v %s = %v; privileged=%v", host["id"], field, host[field], privileged)
					}
				}
				if !privileged && (host["timezone"] != "" || host["override"] != nil) {
					t.Errorf("private host metadata leaked: %v", host)
				}
			}
			used := resp["limits"].([]any)[0].(map[string]any)["used_per_host"].(map[string]any)
			for id := range used {
				if !tc.admin && id != tc.own {
					t.Errorf("foreign per-host count leaked: %v", used)
				}
			}
			want := 1
			if tc.admin {
				want = 2
			} else if tc.own == "" {
				want = 0
			}
			if len(used) != want {
				t.Errorf("used_per_host=%v; want %d entries", used, want)
			}
		})
	}
}

func TestEventTypeHosts_memberCannotVolunteerOtherHost(t *testing.T) {
	h, database, adminKey, _ := setupWorkspaceWithDB(t)
	seedRoleUser(t, database, "member", "member@example.com", 0, 0, "cno_memberhosts")
	seedRoleUser(t, database, "victim", "victim@example.com", 0, 0, "")
	slug, _ := seedEventTypeHTTP(t, h, "cno_memberhosts")
	self := `{"hosts":[{"user_id":"member","role":"required"}]}`
	if rec := putHosts(t, h, slug, "cno_memberhosts", self); rec.Code != http.StatusOK {
		t.Fatalf("self: %d %s", rec.Code, rec.Body.String())
	}
	foreign := `{"hosts":[{"user_id":"victim","role":"required"}]}`
	if rec := putHosts(t, h, slug, "cno_memberhosts", foreign); rec.Code != http.StatusForbidden {
		t.Errorf("foreign: %d; want 403: %s", rec.Code, rec.Body.String())
	}
	hosts := getHosts(t, h, slug, "cno_memberhosts")
	if len(hosts.Items) != 1 || hosts.Items[0].UserID != "member" {
		t.Errorf("rejected PUT changed hosts: %+v", hosts.Items)
	}
	if rec := putHosts(t, h, slug, adminKey, foreign); rec.Code != http.StatusOK {
		t.Fatalf("admin: %d %s", rec.Code, rec.Body.String())
	}
}

func TestTroubleshoot_requiresDate(t *testing.T) {
	h, key, _ := setupWorkspace(t)
	slug, _ := seedEventTypeHTTP(t, h, key)

	req := authReq(http.MethodGet, "/v1/event-types/"+slug+"/troubleshoot", "", key)
	req.SetPathValue("slug", slug)
	rec := httptest.NewRecorder()
	h.RequireAuth(h.TroubleshootSlots)(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d; want 400", rec.Code)
	}
}

func TestTroubleshoot_notFound(t *testing.T) {
	h, key, _ := setupWorkspace(t)
	code, _ := troubleshoot(t, h, key, "no-such-et", troubleshootDate(time.Monday, 7))
	if code != http.StatusNotFound {
		t.Errorf("status = %d; want 404", code)
	}
}

func TestTroubleshoot_unauthorized(t *testing.T) {
	h, key, _ := setupWorkspace(t)
	slug, _ := seedEventTypeHTTP(t, h, key)

	req := authReq(http.MethodGet, "/v1/event-types/"+slug+"/troubleshoot?date="+troubleshootDate(time.Monday, 7), "", "cno_badkey")
	req.SetPathValue("slug", slug)
	rec := httptest.NewRecorder()
	h.RequireAuth(h.TroubleshootSlots)(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d; want 401", rec.Code)
	}
}

func TestTroubleshoot_showsRulesAndSlots(t *testing.T) {
	h, key, _ := setupWorkspace(t)
	slug, _ := seedEventTypeHTTP(t, h, key)

	// seedFullAvailability seeded all 7 days 00:00-23:59 — pick a Monday a
	// week out and expect the breakdown to show that rule and produce slots.
	date := troubleshootDate(time.Monday, 7)
	code, resp := troubleshoot(t, h, key, slug, date)
	mustStatus(t, &httptest.ResponseRecorder{Code: code}, http.StatusOK, "troubleshoot")
	if code != http.StatusOK {
		t.Fatalf("status = %d — %v", code, resp)
	}

	hosts, ok := resp["hosts"].([]any)
	if !ok || len(hosts) != 1 {
		t.Fatalf("hosts = %v; want one host", resp["hosts"])
	}
	host := hosts[0].(map[string]any)
	if rules, _ := host["weekly_rules"].([]any); len(rules) != 1 || rules[0] != "00:00–23:59" {
		t.Errorf("weekly_rules = %v; want [00:00–23:59]", host["weekly_rules"])
	}
	if wins, _ := host["work_windows"].([]any); len(wins) == 0 {
		t.Error("work_windows empty on a ruled day")
	}
	if slots, _ := resp["slots"].([]any); len(slots) == 0 {
		t.Error("slots empty on an open day")
	}
}

func TestTroubleshoot_dayOffExplainsEmptyDay(t *testing.T) {
	h, key, _ := setupWorkspace(t)
	slug, _ := seedEventTypeHTTP(t, h, key)

	date := troubleshootDate(time.Wednesday, 7)
	// Block the whole day.
	body := fmt.Sprintf(`{"date":%q,"reason":"day_off"}`, date)
	req := authReq(http.MethodPost, "/v1/availability-overrides", body, key)
	rec := httptest.NewRecorder()
	h.RequireAuth(h.CreateAvailabilityOverride)(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create override: %d — %s", rec.Code, rec.Body.String())
	}

	code, resp := troubleshoot(t, h, key, slug, date)
	if code != http.StatusOK {
		t.Fatalf("status = %d — %v", code, resp)
	}
	host := resp["hosts"].([]any)[0].(map[string]any)
	ov, ok := host["override"].(map[string]any)
	if !ok || ov["is_available"] != false {
		t.Errorf("override = %v; want is_available=false", host["override"])
	}
	if wins, _ := host["work_windows"].([]any); len(wins) != 0 {
		t.Errorf("work_windows = %v; want empty on a day off", wins)
	}
	if slots, _ := resp["slots"].([]any); len(slots) != 0 {
		t.Errorf("slots = %v; want empty on a day off", slots)
	}
}

func TestTroubleshoot_bookingShowsAsBusy(t *testing.T) {
	h, key, _ := setupWorkspace(t)
	slug, _ := seedEventTypeHTTP(t, h, key)

	date := troubleshootDate(time.Tuesday, 7)
	createBookingViaHTTP(t, h, slug, date+"T10:00:00Z")

	code, resp := troubleshoot(t, h, key, slug, date)
	if code != http.StatusOK {
		t.Fatalf("status = %d — %v", code, resp)
	}
	host := resp["hosts"].([]any)[0].(map[string]any)
	busy, _ := host["busy"].([]any)
	found := false
	for _, b := range busy {
		e := b.(map[string]any)
		if e["source"] == "booking" && e["start"] == date+"T10:00:00Z" {
			found = true
		}
	}
	if !found {
		t.Errorf("no busy entry {source:booking,start:10:00} — busy = %v", busy)
	}
	// And the 10:00 start must be gone from the offered slots.
	for _, s := range resp["slots"].([]any) {
		if s.(map[string]any)["start"] == date+"T10:00:00Z" {
			t.Error("booked 10:00 slot still offered")
		}
	}
}

func TestTroubleshoot_frequencyCapUsed(t *testing.T) {
	h, key, _ := setupWorkspace(t)
	slug, _ := seedEventTypeHTTP(t, h, key)

	// limit_per_day = 1.
	req := authReq(http.MethodPatch, "/v1/event-types/"+slug, `{"limit_per_day":1}`, key)
	req.SetPathValue("slug", slug)
	rec := httptest.NewRecorder()
	h.RequireAuth(h.PatchEventType)(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch limit: %d — %s", rec.Code, rec.Body.String())
	}

	date := troubleshootDate(time.Thursday, 7)
	createBookingViaHTTP(t, h, slug, date+"T10:00:00Z")

	code, resp := troubleshoot(t, h, key, slug, date)
	if code != http.StatusOK {
		t.Fatalf("status = %d — %v", code, resp)
	}
	limits, ok := resp["limits"].([]any)
	if !ok || len(limits) != 1 {
		t.Fatalf("limits = %v; want one entry", resp["limits"])
	}
	l := limits[0].(map[string]any)
	if l["window"] != "day" || l["cap"].(float64) != 1 || l["used"].(float64) != 1 {
		t.Errorf("limits entry = %v; want {window:day,cap:1,used:1}", l)
	}
	// The cap consumed the whole day: no slots should remain.
	if slots, _ := resp["slots"].([]any); len(slots) != 0 {
		t.Errorf("slots = %v; want empty at cap", slots)
	}
}

func TestTroubleshoot_minNoticeBlocksDate(t *testing.T) {
	h, key, _ := setupWorkspace(t)
	slug, _ := seedEventTypeHTTP(t, h, key)

	// A 48h minimum notice makes tomorrow fully blocked for a booker.
	req := authReq(http.MethodPatch, "/v1/event-types/"+slug, `{"min_notice_minutes":2880}`, key)
	req.SetPathValue("slug", slug)
	rec := httptest.NewRecorder()
	h.RequireAuth(h.PatchEventType)(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch notice: %d — %s", rec.Code, rec.Body.String())
	}

	tomorrow := time.Now().UTC().AddDate(0, 0, 1).Format("2006-01-02")
	code, resp := troubleshoot(t, h, key, slug, tomorrow)
	if code != http.StatusOK {
		t.Fatalf("status = %d — %v", code, resp)
	}
	mn, _ := resp["min_notice"].(map[string]any)
	if mn["blocks_date"] != true {
		t.Errorf("min_notice.blocks_date = %v; want true within notice window", mn)
	}
}
