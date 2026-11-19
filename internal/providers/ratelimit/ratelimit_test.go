package ratelimit

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestWait(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	h := func(kv ...string) http.Header {
		x := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			x.Set(kv[i], kv[i+1])
		}
		return x
	}
	cases := []struct {
		name string
		h    http.Header
		want time.Duration
	}{
		{"Retry-After seconds", h("Retry-After", "7"), 7 * time.Second},
		{"Retry-After date", h("Retry-After", now.Add(30*time.Second).Format(http.TimeFormat)), 30 * time.Second},
		{"reset as a Unix time (GitHub)", h("X-RateLimit-Reset", "1795089620"), time.Unix(1795089620, 0).Sub(now)},
		{"reset as seconds (Supabase)", h("X-RateLimit-Reset", "12"), 12 * time.Second},
		{"Retry-After wins", h("Retry-After", "3", "X-RateLimit-Reset", "50"), 3 * time.Second},
		{"nothing named", h(), DefaultWait},
	}
	for _, c := range cases {
		if got := Wait(c.h, now); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestLimited(t *testing.T) {
	gh := http.Header{}
	gh.Set("X-RateLimit-Remaining", "0")
	if !Limited(429, nil) || !Limited(403, gh) || Limited(403, http.Header{}) || Limited(200, gh) {
		t.Error("429, or 403 with nothing remaining, is limited; nothing else is")
	}
}

func TestRetryWaitsOnceAndNeverLong(t *testing.T) {
	var waited []time.Duration
	orig := sleep
	sleep = func(_ context.Context, d time.Duration) error { waited = append(waited, d); return nil }
	defer func() { sleep = orig }()
	short := http.Header{}
	short.Set("Retry-After", "2")
	long := http.Header{}
	long.Set("Retry-After", "3600")
	ctx := context.Background()
	if !Retry(ctx, 429, short) || len(waited) != 1 || waited[0] != 2*time.Second {
		t.Errorf("a short wait should be waited and retried: %v", waited)
	}
	if Retry(ctx, 429, long) || len(waited) != 1 {
		t.Error("an hour's wait should not be waited: the read fails instead")
	}
	if Retry(ctx, 200, short) || Retry(ctx, 500, short) {
		t.Error("only limited answers are retried")
	}
	if !Text("Error: 429 Too Many Requests") || !Text("rate limit exceeded") || Text("not found") {
		t.Error("CLI rate-limit text")
	}
}
