package main

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tinygo-org/tinypass/flashcheck/checks"
	"go.bug.st/serial"
)

// reply is what the board does on one open port.
type reply struct {
	gone     bool   // the port does not open
	dead     bool   // no READY until a reset
	writeErr bool   // the command can not be written
	answer   string // printed after the command, NAME is the case
	closes   bool   // the port closes after the answer, else the board is silent
}

var (
	pass = reply{answer: "RUN NAME\nPASS NAME 0 writes\nEND NAME 0 0ms\nDONE\n"}
	hang = reply{answer: "RUN NAME\n"}
	dead = reply{dead: true}
	gone = reply{gone: true}
)

// scriptPort plays one reply. The script has one reply for each open port.
type scriptPort struct {
	textPort
	t       *testing.T
	script  *[]reply
	reply   reply
	closed  chan struct{}
	timeout time.Duration
	dtr     bool
	rts     bool
}

func (p *scriptPort) Read(b []byte) (int, error) {
	if n, err := p.Reader.Read(b); err == nil {
		return n, nil
	}
	if p.reply.closes {
		return 0, io.EOF
	}
	var expired <-chan time.Time
	if p.timeout != serial.NoTimeout {
		expired = time.After(p.timeout)
	}
	select {
	case <-p.closed:
		return 0, io.EOF
	case <-expired:
		return 0, nil
	}
}

func (p *scriptPort) Write(cmd []byte) (int, error) {
	// With a read timeout, a silent board looks like a closed port.
	if p.timeout != serial.NoTimeout {
		p.t.Error("read timeout left on the port")
	}
	if p.reply.writeErr {
		return 0, errors.New("write failed")
	}
	name := strings.TrimPrefix(strings.TrimSpace(string(cmd)), checks.CmdRun)
	p.Reader = strings.NewReader(strings.ReplaceAll(p.reply.answer, "NAME", name))
	return len(cmd), nil
}

func (p *scriptPort) SetReadTimeout(d time.Duration) error { p.timeout = d; return nil }
func (p *scriptPort) SetDTR(on bool) error                 { p.dtr = on; return nil }
func (p *scriptPort) Close() error                         { close(p.closed); return nil }

// SetRTS ends a dead reply when RTS goes low after it was high, with DTR off.
func (p *scriptPort) SetRTS(on bool) error {
	if p.rts && !on && !p.dtr && p.reply.dead {
		*p.script = (*p.script)[1:]
	}
	p.rts = on
	return nil
}

// opener returns the ports of a script. A dead reply stays until a reset, and
// after the last reply the port is gone. A port can not be opened twice.
func opener(t *testing.T, script []reply) func() (serial.Port, error) {
	var last *scriptPort
	return func() (serial.Port, error) {
		if last != nil {
			select {
			case <-last.closed:
			default:
				t.Error("the port is still open")
			}
		}
		if len(script) == 0 {
			return nil, errors.New("no such port")
		}
		r := script[0]
		if !r.dead {
			script = script[1:]
		}
		if r.gone {
			return nil, errors.New("no such port")
		}
		ready := "READY\n"
		if r.dead {
			ready = ""
		}
		last = &scriptPort{textPort: textPort{Reader: strings.NewReader(ready)}, t: t, script: &script,
			reply: r, closed: make(chan struct{}), timeout: serial.NoTimeout, dtr: true}
		return last, nil
	}
}

func TestRunAll(t *testing.T) {
	closes := reply{answer: "RUN NAME\n", closes: true}
	closesPass := reply{answer: "RUN NAME\nPASS NAME 0 writes\nEND NAME 0 0ms\n", closes: true}
	restartAfterPass := reply{answer: "RUN NAME\nPASS NAME 0 writes\nREADY\n"}
	for _, c := range []struct {
		name   string
		script []reply
		esp32  bool
		ran    int
		failed string
	}{
		{"no fault", []reply{pass, pass, pass, pass}, false, 3, ""},
		{"hung before the first case", []reply{dead, pass, pass, pass, pass}, true, 3, ""},
		{"hang with reset", []reply{pass, hang, dead, pass, pass}, true, 3, "erase"},
		{"hang without reset", []reply{pass, hang, dead, pass, pass}, false, 2, "erase"},
		{"restart after PASS, before END", []reply{pass, restartAfterPass, pass, pass}, false, 3, "erase"},
		{"port gone and back", []reply{pass, closes, gone, gone, pass, pass}, false, 3, "erase"},
		{"port gone", []reply{pass, closes}, true, 2, "erase"},
		{"port closes after PASS", []reply{pass, closesPass, pass, pass}, false, 3, "erase"},
		{"hang after a case", []reply{pass, pass, dead, pass, pass}, true, 3, "erase"},
		{"hang after a case without reset", []reply{pass, pass, dead, pass, pass}, false, 2, "erase"},
		{"hang after the last case", []reply{pass, pass, pass, dead, pass}, true, 3, "end"},
		{"write error", []reply{pass, {writeErr: true}, pass, pass}, false, 3, "erase"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// The bubble has its own clock, so no timeout takes real time.
			synctest.Test(t, func(t *testing.T) {
				ran, failed := runAll(opener(t, c.script), []string{"size", "erase", "end"}, checks.CmdRun, c.esp32)
				if ran != c.ran || !slices.Equal(failed, strings.Fields(c.failed)) {
					t.Errorf("ran %d, failed %v, want %d %q", ran, failed, c.ran, c.failed)
				}
			})
		})
	}
}
