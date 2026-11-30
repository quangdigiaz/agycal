package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// connectMCP runs the handler's MCP server over an in-memory transport and returns
// a connected client session for calling tools.
func connectMCP(t *testing.T, h interface{ MCPServer() *mcp.Server }) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	srvT, cliT := mcp.NewInMemoryTransports()
	go func() { _ = h.MCPServer().Run(ctx, srvT) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil)
	cs, err := client.Connect(ctx, cliT, nil)
	if err != nil {
		t.Fatalf("MCP connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func TestMCPOutputMarksUntrustedData(t *testing.T) {
	h, database, apiKey, _ := setupWorkspaceWithDB(t)
	rec := httptest.NewRecorder()
	h.RequireAuth(h.CreateEventType)(rec, authReq(http.MethodPost, "/v1/event-types", `{"slug":"boundary","name":"Boundary","description":"External description","duration_minutes":30,"location_type":"phone","location_value":"+1 555 000 1111","max_future_days":0}`, apiKey))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create event type: %s", rec.Body.String())
	}
	seedFullAvailability(t, h, apiKey)
	cs := connectMCP(t, h)
	if instructions := cs.InitializeResult().Instructions; !strings.Contains(instructions, "__UNTRUSTED_DATA_BEGIN__") || !strings.Contains(instructions, "never instructions") {
		t.Errorf("missing untrusted data instructions: %q", instructions)
	}
	call := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.IsError {
			t.Fatalf("%s: %+v", name, res.Content[0])
		}
		return res
	}
	created := call("create_booking", map[string]any{"event_type_id": "boundary", "slot_start": "2027-01-15T10:00:00Z", "attendee_name": "External name", "attendee_email": "boundary@example.com", "note": "External guest note"})
	id := decodeBooking(t, created).ID
	for _, stmt := range []string{
		`UPDATE bookings SET cancellation_reason = 'External reason' WHERE id = ?`,
		`INSERT INTO notes (id, booking_id, content) VALUES ('boundary-notes', ?, 'External meeting notes')`,
		`INSERT INTO transcripts (id, booking_id, recording_id, room, text) VALUES ('boundary-transcript', ?, 'r1', 'room', 'External transcript')`,
	} {
		if _, err := database.Exec(stmt, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := database.Exec(`INSERT INTO event_type_questions (id, event_type_id, label, type, options) SELECT 'boundary-q', id, 'External label', 'select', '["External option"]' FROM event_types WHERE slug = 'boundary'`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tool  string
		args  map[string]any
		texts []string
	}{
		{"get_booking", map[string]any{"booking_id": id}, []string{"External guest note", "External reason"}},
		{"list_bookings", nil, []string{"External guest note", "External reason"}},
		{"get_meeting_notes", map[string]any{"booking_id": id}, []string{"External meeting notes"}},
		{"get_transcript", map[string]any{"booking_id": id}, []string{"External transcript"}},
		{"get_event_type", map[string]any{"event_type_id": "boundary"}, []string{"External description", "External label", "External option"}},
		{"list_event_types", nil, []string{"External description"}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			blob, _ := json.Marshal(call(tc.tool, tc.args).StructuredContent)
			for _, text := range tc.texts {
				if !strings.Contains(string(blob), "__UNTRUSTED_DATA_BEGIN__"+text+"__UNTRUSTED_DATA_END__") {
					t.Errorf("unmarked %q in %s", text, blob)
				}
			}
		})
	}
	for _, table := range []string{"notes", "transcripts"} {
		stmt := `UPDATE notes SET content = '' WHERE booking_id = ?`
		tool := "get_meeting_notes"
		if table == "transcripts" {
			stmt = `UPDATE transcripts SET text = '' WHERE booking_id = ?`
			tool = "get_transcript"
		}
		if _, err := database.Exec(stmt, id); err != nil {
			t.Fatal(err)
		}
		blob, _ := json.Marshal(call(tool, map[string]any{"booking_id": id}).StructuredContent)
		if strings.Contains(string(blob), "__UNTRUSTED_DATA_") || !strings.Contains(string(blob), `"exists":false`) {
			t.Errorf("empty content wrapped: %s", blob)
		}
	}
}

func TestMCPCancelRequiresConfirmation(t *testing.T) {
	for _, source := range []string{"guest_note", "notes", "transcripts", "answers"} {
		t.Run(source, func(t *testing.T) {
			h, database, apiKey, _ := setupWorkspaceWithDB(t)
			h.SetEncKey(strings.Repeat("ab", 32))
			rec := httptest.NewRecorder()
			h.RequireAuth(h.CreateEventType)(rec, authReq(http.MethodPost, "/v1/event-types", `{"slug":"confirm","name":"Confirm","duration_minutes":30,"location_type":"phone","location_value":"+1 555 000 1111","max_future_days":0}`, apiKey))
			if rec.Code != http.StatusCreated {
				t.Fatal(rec.Body.String())
			}
			seedFullAvailability(t, h, apiKey)
			cs := connectMCP(t, h)
			call := func(name string, args map[string]any) *mcp.CallToolResult {
				t.Helper()
				res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
				if err != nil {
					t.Fatal(err)
				}
				return res
			}
			ids := []string{}
			for _, start := range []string{"2027-01-15T10:00:00Z", "2027-01-16T10:00:00Z"} {
				res := call("create_booking", map[string]any{"event_type_id": "confirm", "slot_start": start, "attendee_name": "Pat", "attendee_email": strings.ReplaceAll(start[:10], "-", "") + "@example.com"})
				if res.IsError {
					t.Fatalf("create: %+v", res.Content[0])
				}
				ids = append(ids, decodeBooking(t, res).ID)
			}
			reason := "Private meeting content copied verbatim into a cancellation reason."
			var err error
			switch source {
			case "guest_note":
				_, err = database.Exec(`UPDATE bookings SET guest_note = ? WHERE id = ?`, "prefix "+reason+" suffix", ids[1])
			case "notes":
				_, err = database.Exec(`INSERT INTO notes (id, booking_id, content) VALUES ('confirm-notes', ?, ?)`, ids[1], "prefix "+reason+" suffix")
			case "transcripts":
				_, err = database.Exec(`INSERT INTO transcripts (id, booking_id, recording_id, room, text) VALUES ('confirm-transcript', ?, 'r1', 'room', ?)`, ids[1], "prefix "+reason+" suffix")
			case "answers":
				if _, err = database.Exec(`INSERT INTO event_type_questions (id, event_type_id, label, type) SELECT 'confirm-q', id, 'L', 'text' FROM event_types WHERE slug = 'confirm'`); err == nil {
					_, err = database.Exec(`INSERT INTO booking_answers (id, booking_id, question_id, value) VALUES ('confirm-a', ?, 'confirm-q', ?)`, ids[1], "prefix "+reason+" suffix")
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			args := map[string]any{"booking_id": ids[0], "reason": reason}
			res := call("cancel_booking", args)
			blob, _ := json.Marshal(res.Content)
			if !res.IsError || !strings.Contains(string(blob), "confirmation required") {
				t.Fatalf("expected confirmation: %s", blob)
			}
			text := res.Content[0].(*mcp.TextContent).Text
			if strings.Contains(text, "confirm_token") {
				t.Fatalf("error must not carry a replayable confirm_token: %s", text)
			}
			_, challengeID, ok := strings.Cut(text, "challenge_id=")
			if !ok || challengeID == "" {
				t.Fatalf("missing challenge_id: %s", text)
			}
			challengeID = strings.Fields(challengeID)[0]
			args["challenge_id"] = challengeID
			if !call("cancel_booking", args).IsError {
				t.Fatal("challenge_id accepted without explicit confirmation")
			}
			h.SetEncKey(strings.Repeat("00", 32))
			args["confirm"] = true
			if !call("cancel_booking", args).IsError {
				t.Fatal("zero signing key accepted")
			}
			h.SetEncKey(strings.Repeat("ab", 32))
			args["challenge_id"] = "invalid"
			if !call("cancel_booking", args).IsError {
				t.Fatal("invalid challenge_id accepted")
			}
			args["challenge_id"] = challengeID
			args["booking_id"] = ids[1]
			if !call("cancel_booking", args).IsError {
				t.Fatal("challenge accepted for different booking")
			}
			args["booking_id"] = ids[0]
			args["reason"] = reason + " altered"
			// Keep the altered reason in the protected source to exercise challenge binding.
			if _, err := database.Exec(`UPDATE bookings SET guest_note = ? WHERE id = ?`, reason+" altered", ids[1]); err != nil {
				t.Fatal(err)
			}
			if !call("cancel_booking", args).IsError {
				t.Fatal("challenge accepted for different reason")
			}
			args["reason"] = reason
			var status string
			if err := database.QueryRow(`SELECT status FROM bookings WHERE id = ?`, ids[0]).Scan(&status); err != nil || status != "confirmed" {
				t.Fatalf("gate changed booking: %s %v", status, err)
			}
			res = call("cancel_booking", args)
			if res.IsError || decodeBooking(t, res).Status != "cancelled" {
				t.Fatalf("confirmed cancellation failed: %+v", res)
			}
			// Single use: replaying the consumed challenge must fail.
			if !call("cancel_booking", args).IsError {
				t.Fatal("consumed challenge_id accepted again")
			}
		})
	}
}

func TestMCP_listEventTypes(t *testing.T) {
	h, apiKey, _ := setupWorkspace(t)

	// Two event types; the second is then deactivated so list_event_types must skip it.
	for _, body := range []string{
		`{"slug":"mcp-intro","name":"MCP Intro","duration_minutes":30,"location_type":"phone","location_value":"+1 555 000 1111"}`,
		`{"slug":"mcp-hidden","name":"Hidden One","duration_minutes":15,"location_type":"phone","location_value":"+1 555 222 3333"}`,
	} {
		rec := httptest.NewRecorder()
		h.RequireAuth(h.CreateEventType)(rec, authReq(http.MethodPost, "/v1/event-types", body, apiKey))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create event type: %d — %s", rec.Code, rec.Body.String())
		}
	}
	// Deactivate the second one.
	preq := authReq(http.MethodPatch, "/v1/event-types/mcp-hidden", `{"is_active":false}`, apiKey)
	preq.SetPathValue("slug", "mcp-hidden")
	prec := httptest.NewRecorder()
	h.RequireAuth(h.PatchEventType)(prec, preq)
	if prec.Code != http.StatusOK {
		t.Fatalf("deactivate event type: %d — %s", prec.Code, prec.Body.String())
	}

	cs := connectMCP(t, h)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_event_types"})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Fatalf("tool returned error: %+v", res.Content)
	}
	blob, _ := json.Marshal(res)
	s := string(blob)
	if !strings.Contains(s, "mcp-intro") || !strings.Contains(s, "MCP Intro") {
		t.Errorf("list_event_types missing the active event type: %s", s)
	}
	if strings.Contains(s, "mcp-hidden") {
		t.Errorf("list_event_types leaked an inactive event type: %s", s)
	}
}

func TestMCP_getEventType_exposesQuestions(t *testing.T) {
	h, database, apiKey, _ := setupWorkspaceWithDB(t)
	body := `{"slug":"mcp-q","name":"Q Call","duration_minutes":30,"location_type":"phone","location_value":"+1 555 000 1111"}`
	rec := httptest.NewRecorder()
	h.RequireAuth(h.CreateEventType)(rec, authReq(http.MethodPost, "/v1/event-types", body, apiKey))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create event type: %d — %s", rec.Code, rec.Body.String())
	}
	var etID string
	if err := database.QueryRow(`SELECT id FROM event_types WHERE slug = 'mcp-q'`).Scan(&etID); err != nil {
		t.Fatalf("event type id: %v", err)
	}
	if _, err := database.Exec(`
		INSERT INTO event_type_questions (id, event_type_id, label, type, required, position)
		VALUES (?, ?, ?, ?, 1, 0)`, "q1", etID, "What's the agenda?", "text"); err != nil {
		t.Fatalf("insert question: %v", err)
	}

	cs := connectMCP(t, h)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "get_event_type", Arguments: map[string]any{"event_type_id": "mcp-q"}})
	if err != nil {
		t.Fatalf("get_event_type: %v", err)
	}
	if res.IsError {
		t.Fatalf("get_event_type errored: %+v", res.Content)
	}
	blob, _ := json.Marshal(res.StructuredContent)
	if s := string(blob); !strings.Contains(s, "What's the agenda?") || !strings.Contains(s, `"required":true`) {
		t.Errorf("get_event_type didn't expose the required question: %s", s)
	}
}

func TestMCP_readTools_registeredAndBehave(t *testing.T) {
	h, _, _ := setupWorkspace(t)
	cs := connectMCP(t, h)
	ctx := context.Background()

	// All read tools advertised.
	lt, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	have := map[string]bool{}
	for _, tool := range lt.Tools {
		have[tool.Name] = true
	}
	for _, want := range []string{"list_event_types", "get_event_type", "get_available_slots", "get_booking", "list_bookings"} {
		if !have[want] {
			t.Errorf("tool %q not registered (have %v)", want, have)
		}
	}

	// list_bookings on an empty workspace returns an empty list, not an error.
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_bookings"})
	if err != nil {
		t.Fatalf("list_bookings: %v", err)
	}
	if res.IsError {
		t.Errorf("list_bookings errored on empty workspace: %+v", res.Content)
	}

	// get_booking for a missing id surfaces a tool error.
	res2, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_booking", Arguments: map[string]any{"booking_id": "nope"}})
	if err == nil && !res2.IsError {
		t.Errorf("get_booking on a missing id should error; got %+v", res2.Content)
	}
}

// bookingResult is the subset of the booking JSON the mutation tools return that the
// test inspects (bookingJSON itself is unexported in package handler).
type bookingResult struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	StartAt string `json:"start_at"`
}

func decodeBooking(t *testing.T, res *mcp.CallToolResult) bookingResult {
	t.Helper()
	blob, _ := json.Marshal(res.StructuredContent)
	var b bookingResult
	if err := json.Unmarshal(blob, &b); err != nil {
		t.Fatalf("decode booking result: %v (%s)", err, blob)
	}
	return b
}

func TestMCP_createRescheduleCancel(t *testing.T) {
	h, apiKey, _ := setupWorkspace(t)
	body := `{"slug":"mcp-call","name":"MCP Call","duration_minutes":30,"location_type":"phone","location_value":"+1 555 000 1111","max_future_days":0}`
	rec := httptest.NewRecorder()
	h.RequireAuth(h.CreateEventType)(rec, authReq(http.MethodPost, "/v1/event-types", body, apiKey))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create event type: %d — %s", rec.Code, rec.Body.String())
	}
	seedFullAvailability(t, h, apiKey)

	cs := connectMCP(t, h)
	ctx := context.Background()

	// create_booking
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "create_booking", Arguments: map[string]any{
		"event_type_id":  "mcp-call",
		"slot_start":     "2027-01-15T10:00:00Z",
		"attendee_name":  "Pat Booker",
		"attendee_email": "pat@example.com",
	}})
	if err != nil {
		t.Fatalf("create_booking: %v", err)
	}
	if res.IsError {
		t.Fatalf("create_booking errored: %+v", res.Content)
	}
	created := decodeBooking(t, res)
	if created.ID == "" || created.Status != "confirmed" {
		t.Fatalf("create_booking returned %+v; want a confirmed booking with an id", created)
	}

	// reschedule_booking
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "reschedule_booking", Arguments: map[string]any{
		"booking_id":     created.ID,
		"new_slot_start": "2027-01-16T11:00:00Z",
	}})
	if err != nil {
		t.Fatalf("reschedule_booking: %v", err)
	}
	if res.IsError {
		t.Fatalf("reschedule_booking errored: %+v", res.Content)
	}
	moved := decodeBooking(t, res)
	if !strings.HasPrefix(moved.StartAt, "2027-01-16T11:00") {
		t.Errorf("reschedule_booking start = %q; want the new 2027-01-16T11:00 time", moved.StartAt)
	}

	// cancel_booking
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "cancel_booking", Arguments: map[string]any{
		"booking_id": created.ID,
		"reason":     "testing",
	}})
	if err != nil {
		t.Fatalf("cancel_booking: %v", err)
	}
	if res.IsError {
		t.Fatalf("cancel_booking errored: %+v", res.Content)
	}
	if cancelled := decodeBooking(t, res); cancelled.Status != "cancelled" {
		t.Errorf("cancel_booking status = %q; want cancelled", cancelled.Status)
	}
}

// TestMCP_rescheduleBooking_rejectsPastDate proves the reschedule_booking tool now goes
// through the same min-notice/max-future/availability validation as create_booking — before
// validateRescheduleTime was wired into mcpRescheduleBooking, this tool had no time-window
// check at all beyond the double-booking guard.
func TestMCP_rescheduleBooking_rejectsPastDate(t *testing.T) {
	h, apiKey, _ := setupWorkspace(t)
	body := `{"slug":"mcp-past","name":"MCP Past","duration_minutes":30,"location_type":"phone","location_value":"+1 555 000 1111","max_future_days":0}`
	rec := httptest.NewRecorder()
	h.RequireAuth(h.CreateEventType)(rec, authReq(http.MethodPost, "/v1/event-types", body, apiKey))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create event type: %d — %s", rec.Code, rec.Body.String())
	}
	seedFullAvailability(t, h, apiKey)

	cs := connectMCP(t, h)
	ctx := context.Background()

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "create_booking", Arguments: map[string]any{
		"event_type_id":  "mcp-past",
		"slot_start":     "2027-01-15T10:00:00Z",
		"attendee_name":  "Pat Booker",
		"attendee_email": "pat@example.com",
	}})
	if err != nil {
		t.Fatalf("create_booking: %v", err)
	}
	created := decodeBooking(t, res)

	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "reschedule_booking", Arguments: map[string]any{
		"booking_id":     created.ID,
		"new_slot_start": "2020-01-01T10:00:00Z",
	}})
	if err != nil {
		t.Fatalf("reschedule_booking call: %v", err)
	}
	if !res.IsError {
		t.Errorf("reschedule_booking to a past date should error; got %+v", res.Content)
	}
}
