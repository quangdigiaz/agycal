package handler

// Tác giả: Devin (Devin) · Cập nhật: 2026-11-30

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestEmailSendLimiter_RollingWindows(t *testing.T) {
	var l emailSendLimiter
	now := time.Now()
	for i := 0; i < 10; i++ {
		if !l.allow("magic", "a@example.com", now.Add(time.Duration(i/3)*time.Minute)) {
			t.Fatalf("attempt %d blocked before hourly cap", i+1)
		}
	}
	if l.allow("magic", "a@example.com", now.Add(4*time.Minute)) {
		t.Fatal("hourly cap not enforced after minute window expired")
	}
	if !l.allow("magic", "a@example.com", now.Add(time.Hour)) {
		t.Fatal("hour window did not expire at boundary")
	}
	if !l.allow("magic", "b@example.com", now.Add(2*time.Hour)) {
		t.Fatal("new destination blocked")
	}
	if _, ok := l.sends["magic|a@example.com"]; ok {
		t.Fatal("expired destination not cleaned up")
	}
}

func TestEmailSendLimiter_Concurrent(t *testing.T) {
	var l emailSendLimiter
	var allowed atomic.Int32
	var wg sync.WaitGroup
	now := time.Now()
	for range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.allow("reset", "a@example.com", now) {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := allowed.Load(); got != 3 {
		t.Fatalf("allowed=%d; want 3", got)
	}
}
