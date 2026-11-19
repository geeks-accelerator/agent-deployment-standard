// Package railway reads a fleet's Railway configuration through Railway's
// public GraphQL API. It only sends queries: it never writes, deploys or
// changes a setting, and it reads variable names, never their values.
package railway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/providers/ratelimit"
)

// maxBody caps every response, so a broken or hostile endpoint can't exhaust memory.
const maxBody = 64 << 20

// Endpoint is Railway's public GraphQL API.
const Endpoint = "https://backboard.railway.com/graphql/v2"

// Response is one GraphQL answer. Errors can arrive alongside partial data.
type Response struct {
	Data   json.RawMessage `json:"data"`
	Errors []GraphQLError  `json:"errors,omitempty"`
}

// GraphQLError is one entry in a response's errors array.
type GraphQLError struct {
	Message string `json:"message"`
	Path    []any  `json:"path,omitempty"`
}

func (e GraphQLError) Error() string { return e.Message }

// Transport sends one GraphQL query and returns Railway's answer.
type Transport interface {
	Query(ctx context.Context, query string, vars map[string]any) (*Response, error)
}

// FromEnv picks the transport: a token when RAILWAY_API_TOKEN is set (for
// scheduled runs), otherwise the `railway` CLI's own login, so this tool
// never handles a token on a person's machine.
func FromEnv() Transport {
	if token := os.Getenv("RAILWAY_API_TOKEN"); token != "" {
		return &HTTP{Token: token}
	}
	return &CLI{}
}

// CLI runs `railway api`, which uses the person's existing Railway login.
type CLI struct {
	Bin     string        // defaults to "railway"
	Timeout time.Duration // per query; defaults to 90s

	// run executes the command; tests replace it.
	run func(ctx context.Context, bin string, args []string) (stdout, stderr []byte, err error)
}

// Query implements Transport.
func (c *CLI) Query(ctx context.Context, query string, vars map[string]any) (*Response, error) {
	bin := c.Bin
	if bin == "" {
		bin = "railway"
	}
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 90 * time.Second
	}
	run := c.run
	if run == nil {
		run = execRun
	}
	args := []string{"api", "--compact", "--allow-errors"}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v, err := json.Marshal(vars[k])
		if err != nil {
			return nil, fmt.Errorf("railway api: variable %s: %w", k, err)
		}
		args = append(args, "--var", k+"="+string(v))
	}
	args = append(args, query)

	var stdout, stderr []byte
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		qctx, cancel := context.WithTimeout(ctx, timeout)
		stdout, stderr, err = run(qctx, bin, args)
		cancel()
		// The CLI shows only text; a rate-limited query is retried once.
		if err == nil || attempt > 0 || !ratelimit.Text(string(stderr)+string(stdout)) || !ratelimit.PauseText(ctx) {
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("railway api: %w: %s", err, firstLine(stderr))
	}
	// Tolerate a notice printed before the JSON.
	if i := bytes.IndexByte(stdout, '{'); i > 0 {
		stdout = stdout[i:]
	}
	var r Response
	if err := json.Unmarshal(stdout, &r); err != nil {
		return nil, fmt.Errorf("railway api: output isn't JSON (%v): %s", err, firstLine(stdout))
	}
	return &r, nil
}

func execRun(ctx context.Context, bin string, args []string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	out := &capped{limit: maxBody}
	errOut := &capped{limit: 1 << 20}
	cmd.Stdout, cmd.Stderr = out, errOut
	err := cmd.Run()
	if out.over {
		return nil, errOut.Bytes(), fmt.Errorf("response larger than %d bytes", maxBody)
	}
	return out.Bytes(), errOut.Bytes(), err
}

// capped is a buffer that stops growing at limit and remembers it overflowed.
type capped struct {
	bytes.Buffer
	limit int
	over  bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.limit - c.Len(); len(p) > room {
		c.over = true
		if room > 0 {
			c.Buffer.Write(p[:room])
		}
		return len(p), nil
	}
	return c.Buffer.Write(p)
}

// HTTP calls the GraphQL endpoint directly with an account or workspace token.
type HTTP struct {
	Endpoint string // defaults to Endpoint
	Token    string
	Client   *http.Client // defaults to a client with a 90s timeout
}

// Query implements Transport.
func (h *HTTP) Query(ctx context.Context, query string, vars map[string]any) (*Response, error) {
	endpoint := h.Endpoint
	if endpoint == "" {
		endpoint = Endpoint
	}
	client := h.Client
	if client == nil {
		client = &http.Client{Timeout: 90 * time.Second}
	}
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return nil, err
	}
	var status int
	var data []byte
	for attempt := 0; attempt < 2; attempt++ {
		var hdr http.Header
		status, hdr, data, err = h.post(ctx, client, endpoint, body)
		if err != nil {
			return nil, err
		}
		if attempt > 0 || !ratelimit.Retry(ctx, status, hdr) {
			break
		}
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("railway api: HTTP %d: %s", status, firstLine(data))
	}
	var r Response
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("railway api: response isn't JSON: %w", err)
	}
	return &r, nil
}

// post sends one request and reads the capped answer.
func (h *HTTP) post(ctx context.Context, client *http.Client, endpoint string, body []byte) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+h.Token)
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("railway api: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return 0, nil, nil, fmt.Errorf("railway api: reading response: %w", err)
	}
	if len(data) > maxBody {
		return 0, nil, nil, fmt.Errorf("railway api: response larger than %d bytes", maxBody)
	}
	return resp.StatusCode, resp.Header, data, nil
}

// errNoData is returned when Railway answers with errors and no data at all.
var errNoData = errors.New("no data")

func firstLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}
