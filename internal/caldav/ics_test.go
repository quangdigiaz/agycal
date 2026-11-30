package caldav

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// Many folded continuation lines must produce the right logical line without the
// old O(n^2) copy-per-continuation cost. Correctness is the assertion; staying
// under the line cap proves the fast path runs.
func TestUnfold_Linear(t *testing.T) {
	const n = 40000 // under maxICSLines but large enough to expose O(n²) copying
	var b strings.Builder
	b.WriteString("DESCRIPTION:")
	for i := 0; i < n; i++ {
		b.WriteString("\r\n x")
	}
	lines, err := unfold(context.Background(), b.String())
	if err != nil {
		t.Fatalf("unfold: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("got %d logical lines; want 1", len(lines))
	}
	want := "DESCRIPTION:" + strings.Repeat("x", n)
	if lines[0] != want {
		t.Fatalf("unfolded line mismatch (len %d, want %d)", len(lines[0]), len(want))
	}
}

func TestUnfold_basic(t *testing.T) {
	data := "BEGIN:VCALENDAR\r\nSUMMARY:long\r\n continued\r\n\tmore\n\nEND:VCALENDAR\n"
	lines, err := unfold(context.Background(), data)
	if err != nil {
		t.Fatalf("unfold: %v", err)
	}
	want := []string{"BEGIN:VCALENDAR", "SUMMARY:longcontinuedmore", "END:VCALENDAR"}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines %v; want %d", len(lines), lines, len(want))
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("line %d = %q; want %q", i, lines[i], want[i])
		}
	}
}

func TestUnfold_RejectsOversized(t *testing.T) {
	// More physical lines than maxICSLines.
	var b strings.Builder
	for i := 0; i < maxICSLines+1; i++ {
		b.WriteString("X:1\n")
	}
	if _, err := unfold(context.Background(), b.String()); !errors.Is(err, ErrICSTooLarge) {
		t.Fatalf("over line count: err = %v; want ErrICSTooLarge", err)
	}

	// One logical line grown past maxICSLineLen via continuations.
	b.Reset()
	b.WriteString("DESCRIPTION:start\n")
	for i := 0; i < maxICSLineLen/64+2; i++ {
		b.WriteString(" " + strings.Repeat("y", 64) + "\n")
	}
	if _, err := unfold(context.Background(), b.String()); !errors.Is(err, ErrICSTooLarge) {
		t.Fatalf("over line length: err = %v; want ErrICSTooLarge", err)
	}

	// A single physical line over the cap.
	b.Reset()
	b.WriteString("SUMMARY:" + strings.Repeat("z", maxICSLineLen))
	if _, err := unfold(context.Background(), b.String()); !errors.Is(err, ErrICSTooLarge) {
		t.Fatalf("single long line: err = %v; want ErrICSTooLarge", err)
	}
}

// An oversized VCALENDAR from a CalDAV server must fail fast through the public path.
func TestParseVEvents_RejectsOversized(t *testing.T) {
	var b strings.Builder
	for i := 0; i < maxICSLines+1; i++ {
		b.WriteString("X-FOO:1\n")
	}
	if _, err := parseVEvents(context.Background(), b.String()); !errors.Is(err, ErrICSTooLarge) {
		t.Fatalf("err = %v; want ErrICSTooLarge", err)
	}
}

func TestParseICSDuration_Large(t *testing.T) {
	cases := []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		{"PT1H30M", 90 * time.Minute, true},
		{"P1D", 24 * time.Hour, true},
		{"-PT15M", -15 * time.Minute, true},
		{"P2W", 14 * 24 * time.Hour, true},
		{"P99999D", time.Duration(99999) * 24 * time.Hour, true},
		{"PT123456789S", time.Duration(123456789) * time.Second, true},
		{"P99999999999999999D", 0, false}, // overflows sanity bound
		{"PT", 0, true},                   // no components — matches old behaviour (n=0)
		{"", 0, false},
		{"X1D", 0, false},
	}
	for _, c := range cases {
		got, ok := parseICSDuration(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("parseICSDuration(%q) = (%v, %v); want (%v, %v)", c.in, got, ok, c.want, c.ok)
		}
	}
}
