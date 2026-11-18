package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/geeks-accelerator/agent-deployment-standard/internal/version"
)

func TestRun(t *testing.T) {
	cases := []struct {
		args     []string
		code     int
		stdout   string
		stderrOK bool
	}{
		{[]string{"--version"}, 0, "deployment-audit v" + version.Version, false},
		{[]string{"--help"}, 0, "Usage:", false},
		{nil, 2, "", true},
		{[]string{"--nope"}, 2, "", true},
	}
	for _, c := range cases {
		var out, errOut bytes.Buffer
		if got := run(c.args, &out, &errOut); got != c.code {
			t.Errorf("run(%v) = %d, want %d", c.args, got, c.code)
		}
		if !strings.Contains(out.String(), c.stdout) {
			t.Errorf("run(%v) stdout %q, want it to contain %q", c.args, out.String(), c.stdout)
		}
		if c.stderrOK != (errOut.Len() > 0) {
			t.Errorf("run(%v) stderr %q", c.args, errOut.String())
		}
	}
}
