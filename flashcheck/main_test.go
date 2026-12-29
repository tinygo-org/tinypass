package main

import (
	"io"
	"strings"
	"testing"

	"github.com/tinygo-org/tinypass/flashcheck/checks"
	"go.bug.st/serial"
)

func TestSelect(t *testing.T) {
	if got, err := selectCases(nil); err != nil || strings.Join(got, " ") != "size erase address aligned read unaligned buffer pieces end bounds" {
		t.Errorf("default cases: %v %v", got, err)
	}
	if got, err := selectCases([]string{"constant", "size"}); err != nil || strings.Join(got, " ") != "size constant" {
		t.Errorf("named cases: %v %v", got, err)
	}
	if _, err := selectCases([]string{"size", "typo"}); err == nil {
		t.Error("no error for an unknown case")
	}
}

// textPort is a port on which the board already printed all its output.
type textPort struct {
	serial.Port
	io.Reader
}

func (textPort) ResetInputBuffer() error      { return nil }
func (textPort) Write(p []byte) (int, error)  { return len(p), nil }
func (p textPort) Read(b []byte) (int, error) { return p.Reader.Read(b) }

func TestRunCase(t *testing.T) {
	const (
		sizePass  = "RUN size\nPASS size 0 writes\nEND size 0 0ms\nDONE\n"
		sizeFail  = "RUN size\nFAIL size size x\nEND size 1 0ms\nDONE\n"
		erasePass = "READY\nRUN erase\nPASS erase 8 writes\nEND erase 0 9ms\nDONE\n"
		eraseFail = "READY\nRUN erase\nFAIL erase erase x\nEND erase 1 9ms\nDONE\n"
	)
	for _, c := range []struct {
		name, output string
		want         bool
	}{
		{"pass", erasePass, true},
		{"fail", eraseFail, false},
		{"skip", "RUN erase\nSKIP erase x\nEND erase 0 0ms\nDONE\n", false},
		// The board restarted and read a command that was sent twice.
		{"pass after a restart", "RUN erase\nREADY\nRUN erase\nPASS erase 8 writes\nEND erase 0 9ms\nDONE\n", false},
		{"pass after a restart without READY", "RUN erase\nRUN erase\nPASS erase 8 writes\nEND erase 0 9ms\nDONE\n", false},
		{"pass before a second run of the case", erasePass + erasePass, true},
		{"old program", "UNKNOWN erase\nDONE\n", false},
		// The case before ran twice, because its command was sent twice.
		{"pass after a repeated case", sizePass + erasePass, true},
		{"fail after a repeated case", sizePass + eraseFail, false},
		{"pass after a repeated case that failed", sizeFail + erasePass, true},
		{"pass after the end of a repeated case", "END size 0 0ms\nDONE\n" + erasePass, true},
	} {
		if got := runCase(textPort{Reader: strings.NewReader(c.output)}, checks.CmdRun, "erase"); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestSummary(t *testing.T) {
	names := []string{"size", "erase", "end"}
	for _, c := range []struct {
		ran    int
		failed []string
		want   string
	}{
		{3, nil, "3 of 3 cases passed\n"},
		{3, []string{"erase"}, "2 of 3 cases passed\nnot passed: erase\n"},
		{2, []string{"erase"}, "1 of 3 cases passed\nnot passed: erase\nnot run: end\n"},
	} {
		if got := summary(names, c.ran, c.failed); got != c.want {
			t.Errorf("ran %d: got %q", c.ran, got)
		}
	}
}
