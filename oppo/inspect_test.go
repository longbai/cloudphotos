package oppo

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// Optional smoke test against the public sign-in page. Never log a QR payload.
func TestInspectHome(t *testing.T) {
	if os.Getenv("CLOUDPHOTOS_TEST_HOME") != "1" {
		t.Skip("opt-in live OPPO terminal QR test")
	}
	want := 1
	timeout := 45 * time.Second
	if os.Getenv("CLOUDPHOTOS_TEST_QR_REFRESH") == "1" {
		want = 2
		timeout = 150 * time.Second
	}
	var previous string
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	shown := errors.New("QR rendered")
	b, err := LoginQR(ctx, t.TempDir(), func(s string) error {
		if len(s) == 0 {
			t.Fatal("empty QR")
		}
		if previous == s {
			t.Fatal("stale login code")
		}
		previous = s
		want--
		if want == 0 {
			return shown
		}
		return nil
	})
	if b != nil {
		b.Close()
	}
	if !errors.Is(err, shown) {
		t.Fatalf("no QR: %v", err)
	}
}

func TestQRExpiry(t *testing.T) {
	now := time.Now()
	q := qrLogin{shownAt: now}
	if q.shouldRefresh("QR visible", now.Add(10*time.Second)) || q.shouldRefresh("expired", now.Add(20*time.Second)) {
		t.Fatal("did not wait for site refresh")
	}
	if !q.shouldRefresh("expired", now.Add(27*time.Second)) {
		t.Fatal("stale QR fallback missing")
	}
	for _, state := range []string{"scanned", "verification", "agreement"} {
		q.shownAt = now
		if q.shouldRefresh(state, now.Add(5*time.Minute)) || q.shouldRefresh("QR visible", now.Add(6*time.Minute)) {
			t.Fatal("interrupted confirmation", state)
		}
	}
	q.shownAt = now
	if !q.shouldRefresh("QR visible", now.Add(91*time.Second)) {
		t.Fatal("stale visible QR not replaced")
	}
}
