// Package github reads the GitHub settings the standard checks, through
// GitHub's REST API. It only sends GET requests and never reads a secret:
// secret-scanning alerts are counted with hide_secret=true.
package github

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/textproto"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/ratelimit"
)

const (
	apiBase = "https://api.github.com/"
	maxBody = 32 << 20
)

// Response is one REST answer.
type Response struct {
	Status int
	Body   []byte
	Next   string      // the next page's path, from the Link header
	Header http.Header // for rate limits
}

// get sends a request through once, and once more when GitHub says to wait.
func get(ctx context.Context, once func() (*Response, error)) (*Response, error) {
	r, err := once()
	if err == nil && ratelimit.Retry(ctx, r.Status, r.Header) {
		r, err = once()
	}
	return r, err
}

// Transport sends one GET.
type Transport interface {
	Get(ctx context.Context, path string) (*Response, error)
}

// FromEnv uses GITHUB_TOKEN (or GH_TOKEN) when set, and otherwise the gh
// CLI's own login, so this tool never handles a token on a person's machine.
func FromEnv() Transport {
	for _, k := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if tok := os.Getenv(k); tok != "" {
			return &HTTP{Token: tok}
		}
	}
	return &CLI{}
}

var nextLink = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

func nextPath(link string) string {
	m := nextLink.FindStringSubmatch(link)
	if m == nil {
		return ""
	}
	return strings.TrimPrefix(m[1], apiBase)
}

// CLI runs `gh api --include`.
type CLI struct {
	Timeout time.Duration
	run     func(ctx context.Context, args []string) ([]byte, []byte, error)
}

// Get implements Transport.
func (c *CLI) Get(ctx context.Context, path string) (*Response, error) {
	run := c.run
	if run == nil {
		run = func(ctx context.Context, args []string) ([]byte, []byte, error) {
			cmd := exec.CommandContext(ctx, "gh", args...)
			var out, errOut bytes.Buffer
			cmd.Stdout, cmd.Stderr = &limited{w: &out, n: maxBody}, &limited{w: &errOut, n: 1 << 16}
			err := cmd.Run()
			return out.Bytes(), errOut.Bytes(), err
		}
	}
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	return get(ctx, func() (*Response, error) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		// gh exits non-zero on 4xx but still prints the status line and body.
		stdout, stderr, err := run(ctx, []string{"api", "--method", "GET", "--include",
			"-H", "Accept: application/vnd.github+json", "-H", "X-GitHub-Api-Version: 2022-11-28", path})
		if !bytes.HasPrefix(stdout, []byte("HTTP/")) {
			if err == nil {
				err = fmt.Errorf("no HTTP response")
			}
			return nil, fmt.Errorf("gh api %s: %v: %s", path, err, firstLine(stderr))
		}
		return parseIncluded(stdout)
	})
}

// parseIncluded reads `gh api --include` output: a status line, headers, a blank line, the body.
func parseIncluded(b []byte) (*Response, error) {
	r := bufio.NewReader(bytes.NewReader(b))
	status, err := r.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("gh api: short response")
	}
	var code int
	if f := strings.Fields(status); len(f) >= 2 {
		fmt.Sscanf(f[1], "%d", &code)
	}
	hdr, err := textproto.NewReader(r).ReadMIMEHeader()
	if err != nil && err != io.EOF {
		return nil, fmt.Errorf("gh api: headers: %w", err)
	}
	body, _ := io.ReadAll(r)
	return &Response{Status: code, Body: body, Next: nextPath(hdr.Get("Link")), Header: http.Header(hdr)}, nil
}

// HTTP calls the REST API with a token.
type HTTP struct {
	Token  string
	Base   string // defaults to https://api.github.com/
	Client *http.Client
}

// Get implements Transport.
func (h *HTTP) Get(ctx context.Context, path string) (*Response, error) {
	base := h.Base
	if base == "" {
		base = apiBase
	}
	client := h.Client
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	return get(ctx, func() (*Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+strings.TrimPrefix(path, "/"), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("Authorization", "Bearer "+h.Token)
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("github: %w", err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		if err != nil {
			return nil, err
		}
		if len(body) > maxBody {
			return nil, fmt.Errorf("github: response larger than %d bytes", maxBody)
		}
		return &Response{Status: resp.StatusCode, Body: body, Next: nextPath(resp.Header.Get("Link")), Header: resp.Header}, nil
	})
}

type limited struct {
	w io.Writer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if l.n <= 0 {
		return len(p), nil
	}
	q := p
	if len(q) > l.n {
		q = q[:l.n]
	}
	l.n -= len(q)
	l.w.Write(q)
	return len(p), nil
}

func firstLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
