package handler

import (
	"testing"
	"time"
)

func TestGetSlots_ClampsRange(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	today := now.Truncate(24 * time.Hour)
	for _, tc := range []struct {
		name                string
		from                string
		maxFuture, wantDays int
	}{
		{"ancient start", "0001-01-01", 60, 60},
		{"yesterday", "2026-06-14", 60, 60},
		{"unlimited", "0001-01-01", 0, 365},
		{"oversized setting", "0001-01-01", 1000000, 366},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Exercise the parser used by GetSlots before availability is loaded.
			from, to, ok := parseDateRangeStr(tc.from, "9999-12-31", now, tc.maxFuture)
			if !ok || !from.Equal(today) || !to.Equal(today.AddDate(0, 0, tc.wantDays)) {
				t.Fatalf("range = %v .. %v, ok=%v; want today .. today+%d", from, to, ok, tc.wantDays)
			}
		})
	}
}

func TestParseDateRange_zeroMaxFuture_defaultsToOneYear(t *testing.T) {
	// MaxFutureDays=0 must be treated as 365, not 0, so omitting to= gives a
	// full-year window rather than collapsing to today.
	now := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)
	from, to, ok := parseDateRangeStr("", "", now, 0)
	if !ok {
		t.Fatal("parseDateRangeStr returned ok=false; want ok=true")
	}
	if !from.Equal(now) {
		t.Errorf("from = %v; want %v (today)", from, now)
	}
	wantTo := now.AddDate(0, 0, 365)
	if !to.Equal(wantTo) {
		t.Errorf("to = %v; want %v (today+365)", to, wantTo)
	}
}

func TestParseDateRange_farFutureToParam_clampedToEffectiveCap(t *testing.T) {
	// Caller-supplied to=9999-12-31 must be clamped to prevent CPU DoS.
	now := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)
	_, to, ok := parseDateRangeStr("", "9999-12-31", now, 60)
	if !ok {
		t.Fatal("parseDateRangeStr returned ok=false")
	}
	wantCap := now.AddDate(0, 0, 60)
	if to.After(wantCap) {
		t.Errorf("to = %v; want <= cap %v", to, wantCap)
	}
}

func TestParseDateRange_farFutureToParam_zeroMax_clampedToOneYear(t *testing.T) {
	// With MaxFutureDays=0 (unlimited), far-future to= is still clamped to 365.
	now := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)
	_, to, ok := parseDateRangeStr("", "9999-12-31", now, 0)
	if !ok {
		t.Fatal("parseDateRangeStr returned ok=false")
	}
	wantCap := now.AddDate(0, 0, 365)
	if to.After(wantCap) {
		t.Errorf("to = %v; want <= 1-year cap %v", to, wantCap)
	}
}

func TestParseDateRange_validExplicitRange(t *testing.T) {
	now := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)
	from, to, ok := parseDateRangeStr("2026-06-16", "2026-06-18", now, 60)
	if !ok {
		t.Fatal("parseDateRangeStr returned ok=false for valid range")
	}
	wantFrom := time.Date(2026, 6, 16, 0, 0, 0, 0, time.UTC)
	wantTo := time.Date(2026, 6, 18, 0, 0, 0, 0, time.UTC)
	if !from.Equal(wantFrom) {
		t.Errorf("from = %v; want %v", from, wantFrom)
	}
	if !to.Equal(wantTo) {
		t.Errorf("to = %v; want %v", to, wantTo)
	}
}

func TestParseDateRange_toBeforeFrom_returnsNotOk(t *testing.T) {
	now := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)
	if _, _, ok := parseDateRangeStr("2026-06-18", "2026-06-16", now, 60); ok {
		t.Error("parseDateRangeStr returned ok=true for to < from; want ok=false")
	}
}

func TestParseDateRange_malformedDate_returnsNotOk(t *testing.T) {
	now := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)
	if _, _, ok := parseDateRangeStr("not-a-date", "", now, 60); ok {
		t.Error("parseDateRangeStr returned ok=true for malformed date; want ok=false")
	}
}
