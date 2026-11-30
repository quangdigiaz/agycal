package mailer

import (
	"context"
	"strings"
	"testing"
)

func TestBuildICS_request(t *testing.T) {
	d := testBookingData()
	d.ICSSequence = 0
	got := string(BuildICS(d, "REQUEST"))

	for _, want := range []string{
		"BEGIN:VCALENDAR", "VERSION:2.0", "METHOD:REQUEST",
		"BEGIN:VEVENT", "UID:01J4TEST@calnode", "SEQUENCE:0",
		"DTSTART:20260615T090000Z", "DTEND:20260615T093000Z",
		"SUMMARY:30-Minute Call", "STATUS:CONFIRMED",
		"ORGANIZER;CN=\"Alice Host\":mailto:host@example.com",
		"ATTENDEE;CN=\"Bob Booker\";RSVP=TRUE:mailto:bob@example.com",
		"END:VEVENT", "END:VCALENDAR",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("ICS missing %q\n---\n%s", want, got)
		}
	}
	if !strings.HasSuffix(got, "END:VCALENDAR\r\n") {
		t.Error("ICS must use CRLF line endings")
	}
}

func TestBuildICS_cancel(t *testing.T) {
	d := testBookingData()
	got := string(BuildICS(d, "CANCEL"))
	if !strings.Contains(got, "METHOD:CANCEL") {
		t.Error("cancel ICS missing METHOD:CANCEL")
	}
	if !strings.Contains(got, "STATUS:CANCELLED") {
		t.Error("cancel ICS missing STATUS:CANCELLED")
	}
}

// A Calnode-sent invite exists to keep the host's address off the booker's calendar, so a
// missing sender identity must drop ORGANIZER, never quietly fall back to the host.
func TestBuildICS_hideHostNeverFallsBackToHost(t *testing.T) {
	d := testBookingData()
	d.HideHostInInvite = true
	d.InviteOrganizerName, d.InviteOrganizerEmail = "Team", "bookings@team.example"
	got := string(BuildICS(d, "REQUEST"))
	if !strings.Contains(got, `ORGANIZER;CN="Team":mailto:bookings@team.example`) {
		t.Errorf("ORGANIZER is not the instance sender:\n%s", got)
	}

	d.InviteOrganizerName, d.InviteOrganizerEmail = "", ""
	got = string(BuildICS(d, "REQUEST"))
	if strings.Contains(got, "ORGANIZER") || strings.Contains(got, d.HostEmail) {
		t.Errorf("with no sender identity the invite fell back to the host:\n%s", got)
	}
}

// A host's own copy of a Calnode-invited booking must never list the booker: a calendar
// client holding them as a guest could re-invite them from the host's own account.
func TestICSAttachment_withoutAttendeeIsPublish(t *testing.T) {
	d := testBookingData()
	d.ICSWithoutAttendee = true
	for _, method := range []string{"REQUEST", "CANCEL"} {
		a := icsAttachment(d, method)
		got := string(a.Content)
		if strings.Contains(got, "ATTENDEE") || strings.Contains(got, d.OrganizerEmail) {
			t.Errorf("%s: host copy lists the booker:\n%s", method, got)
		}
		if !strings.Contains(got, "METHOD:PUBLISH") || !strings.HasSuffix(a.ContentType, "method=PUBLISH") {
			t.Errorf("%s: attendee-less copy not sent as PUBLISH (content type %q):\n%s", method, a.ContentType, got)
		}
	}
	if got := string(BuildICS(d, "CANCEL")); !strings.Contains(got, "STATUS:CANCELLED") {
		t.Errorf("a cancelled host copy lost STATUS:CANCELLED:\n%s", got)
	}
}

func TestBuildICS_escapesText(t *testing.T) {
	d := testBookingData()
	d.EventTypeName = "Strategy, Planning; Q3"
	got := string(BuildICS(d, "REQUEST"))
	if !strings.Contains(got, `SUMMARY:Strategy\, Planning\; Q3`) {
		t.Errorf("commas/semicolons not escaped in SUMMARY:\n%s", got)
	}
}

func TestBuildICS_foldsLongLines(t *testing.T) {
	d := testBookingData()
	d.LocationValue = "https://meet.example.com/" + strings.Repeat("x", 200)
	got := string(BuildICS(d, "REQUEST"))
	for _, line := range strings.Split(got, "\r\n") {
		// Continuation lines start with a space; every physical line must be ≤75 octets.
		if len(line) > 75 {
			t.Errorf("unfolded line exceeds 75 octets (%d): %q", len(line), line)
		}
	}
	// And it must still rejoin to contain the full URL when unfolded.
	unfolded := strings.ReplaceAll(got, "\r\n ", "")
	if !strings.Contains(unfolded, d.LocationValue) {
		t.Error("folded LOCATION does not unfold back to the original URL")
	}
}

// A booker name containing CR/LF must not inject extra content lines into the
// invite — control chars are stripped from parameter values.
func TestBuildICS_StripsCRLF(t *testing.T) {
	d := testBookingData()
	d.OrganizerName = "Evil\r\nATTENDEE:mailto:x@y"
	d.EventTypeName = "Call\rLOCATION:secret"
	got := string(BuildICS(d, "REQUEST"))

	for _, line := range strings.Split(strings.TrimRight(got, "\r\n"), "\r\n") {
		if strings.HasPrefix(line, " ") {
			continue // RFC 5545 continuation of the previous line
		}
		// The injected properties would appear as their own content lines.
		if strings.HasPrefix(line, "ATTENDEE:") || strings.HasPrefix(line, "LOCATION:secret") {
			t.Errorf("injected content line survived sanitising: %q\n---\n%s", line, got)
		}
	}
	if strings.Contains(got, "Evil\r\n") || strings.Contains(got, "Call\r") {
		t.Errorf("raw CR/LF made it into the ICS:\n%s", got)
	}
}

// HideManageLink (set for host notifications) must keep the booker's manage
// token out of the host's invite.ics too — the DESCRIPTION embedded it.
func TestBuildICS_HideManageLink(t *testing.T) {
	d := testBookingData()
	d.ManageURL = "https://calnode.example.com/manage/secrettoken123"

	d.HideManageLink = true
	hidden := string(BuildICS(d, "REQUEST"))
	if strings.Contains(hidden, "/manage/") || strings.Contains(hidden, "secrettoken123") {
		t.Errorf("HideManageLink=true still leaks the manage URL into the ICS:\n%s", hidden)
	}

	d.HideManageLink = false
	shown := string(BuildICS(d, "REQUEST"))
	if !strings.Contains(shown, "secrettoken123") {
		t.Errorf("HideManageLink=false dropped the manage URL:\n%s", shown)
	}

	// The same leak existed in the "add to calendar" link bodies (calDetails).
	d.HideManageLink = true
	if u := d.GoogleCalURL(); strings.Contains(u, "secrettoken123") {
		t.Errorf("HideManageLink=true leaks manage token into GoogleCalURL: %s", u)
	}
	if u := d.OutlookCalURL(); strings.Contains(u, "secrettoken123") {
		t.Errorf("HideManageLink=true leaks manage token into OutlookCalURL: %s", u)
	}
}

func TestSendConfirmationToAttendee_attachesICSWhenFlagged(t *testing.T) {
	cap := &captureMailer{}
	d := testBookingData()
	d.AttachICS = true
	if err := SendConfirmationToAttendee(context.Background(), cap, d); err != nil {
		t.Fatalf("send: %v", err)
	}
	msg := cap.all()[0]
	if len(msg.Attachments) != 1 {
		t.Fatalf("got %d attachments; want 1", len(msg.Attachments))
	}
	a := msg.Attachments[0]
	if a.Filename != "invite.ics" {
		t.Errorf("attachment filename = %q; want invite.ics", a.Filename)
	}
	if !strings.Contains(a.ContentType, "text/calendar") || !strings.Contains(a.ContentType, "method=REQUEST") {
		t.Errorf("attachment content-type = %q; want text/calendar method=REQUEST", a.ContentType)
	}
}

func TestSendConfirmationToAttendee_noICSByDefault(t *testing.T) {
	cap := &captureMailer{}
	if err := SendConfirmationToAttendee(context.Background(), cap, testBookingData()); err != nil {
		t.Fatalf("send: %v", err)
	}
	if n := len(cap.all()[0].Attachments); n != 0 {
		t.Errorf("got %d attachments; want 0 when AttachICS is false", n)
	}
}

func TestSendConfirmationToHost_attachesICSWhenFlagged(t *testing.T) {
	cap := &captureMailer{}
	d := testBookingData()
	d.AttachICS = true
	if err := SendConfirmationToHost(context.Background(), cap, d); err != nil {
		t.Fatalf("send: %v", err)
	}
	msg := cap.all()[0]
	if len(msg.Attachments) != 1 || msg.Attachments[0].Filename != "invite.ics" {
		t.Fatalf("host email should carry the invite.ics attachment; got %d", len(msg.Attachments))
	}
}

func TestBuildRaw_multipartWithICS(t *testing.T) {
	s := smtpForTest()
	d := testBookingData()
	d.AttachICS = true
	raw := string(mustBuildRaw(t, s, Message{
		To:          []string{"bob@example.com"},
		Subject:     "Booking confirmed",
		Text:        "body text",
		Attachments: []Attachment{icsAttachment(d, "REQUEST")},
	}))

	if !strings.Contains(raw, "Content-Type: multipart/mixed; boundary=") {
		t.Error("missing multipart/mixed content type")
	}
	if !strings.Contains(raw, "Content-Type: text/calendar; charset=utf-8; method=REQUEST") {
		t.Error("missing text/calendar part")
	}
	if !strings.Contains(raw, `Content-Disposition: attachment; filename="invite.ics"`) {
		t.Error("missing attachment disposition")
	}
	if !strings.Contains(raw, "body text") {
		t.Error("missing text body part")
	}
}
