// Package ratelimit decides what a transport does when a provider says it's
// sending too many requests. Every transport waits once, if the provider asks
// for a short wait, then retries once. It never loops: a provider's limit is
// shared with the account's other tools, such as deploy agents, and a scorecard
// that kept retrying would use up their budget too.
package ratelimit

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// MaxWait is the longest a transport waits before its one retry. A provider
// asking for longer (an hourly budget used up) gets no retry: the read fails,
// and the items that need it report "not checked".
const MaxWait = 60 * time.Second

// DefaultWait is used when a limited answer names no wait. Tests shorten it.
var DefaultWait = 10 * time.Second

// Limited reports whether an HTTP answer means "too many requests": 429, or
// GitHub's 403 with no requests remaining.
func Limited(status int, h http.Header) bool {
	return status == http.StatusTooManyRequests ||
		status == http.StatusForbidden && h.Get("X-RateLimit-Remaining") == "0"
}

// Wait is how long the provider asks the caller to wait: Retry-After (seconds
// or a date), else X-RateLimit-Reset (a Unix time, or seconds from now), else
// DefaultWait.
func Wait(h http.Header, now time.Time) time.Duration {
	if v := strings.TrimSpace(h.Get("Retry-After")); v != "" {
		if s, err := strconv.Atoi(v); err == nil {
			return time.Duration(s) * time.Second
		}
		if t, err := http.ParseTime(v); err == nil {
			return t.Sub(now)
		}
	}
	if v := strings.TrimSpace(h.Get("X-RateLimit-Reset")); v != "" {
		if s, err := strconv.ParseInt(v, 10, 64); err == nil {
			if s > 1_000_000_000 {
				return time.Unix(s, 0).Sub(now)
			}
			return time.Duration(s) * time.Second
		}
	}
	return DefaultWait
}

// sleep waits for d or until ctx ends; tests replace it.
var sleep = func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Pause waits as the provider asked and reports whether to retry: true after
// a wait of at most MaxWait, false when the wait is longer or ctx ended.
func Pause(ctx context.Context, h http.Header) bool {
	d := Wait(h, time.Now())
	if d < 0 {
		d = 0
	}
	if d > MaxWait {
		return false
	}
	return sleep(ctx, d) == nil
}

// Retry reports whether to send a request again: the answer was limited, and
// Pause waited for it. Transports call it after their first attempt only.
func Retry(ctx context.Context, status int, h http.Header) bool {
	return Limited(status, h) && Pause(ctx, h)
}

// Text reports whether a CLI's error output means it was rate limited, for
// transports that only see text.
func Text(out string) bool {
	s := strings.ToLower(out)
	return strings.Contains(s, "429") || strings.Contains(s, "too many requests") || strings.Contains(s, "rate limit")
}

// PauseText waits DefaultWait after a CLI reported a rate limit, and reports
// whether to retry.
func PauseText(ctx context.Context) bool { return sleep(ctx, DefaultWait) == nil }
