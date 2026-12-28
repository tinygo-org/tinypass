// Package host runs host-side serial sessions for tinypass hardware tests.
package host

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"

	"go.bug.st/serial"
)

// Options configures a host test session against a DUT serial port.
type Options struct {
	PortName       string
	Cmd            []byte
	Timeout        time.Duration
	IgnorePrefixes []string
	StartLine      string
	IsStarted      func(string) bool
	OnLine         func(serial.Port, string) bool
	NoReadyResend  bool
	// OnAbort, if set, runs after a write error, a timeout or a closed port.
	// RunSession then returns a failure instead of ending the program.
	OnAbort func()
}

// Run opens opts.PortName at 115200 baud, runs one session, and exits 0 if no
// check failed, 1 if any failed, or 2 on open/write/timeout error.
func Run(opts Options) {
	port, err := serial.Open(opts.PortName, &serial.Mode{BaudRate: 115200})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	defer port.Close()

	fails := RunSession(port, opts)
	if fails > 0 {
		os.Exit(1)
	}
}

// RunSession drives one DUT test session on an already-open serial port and
// returns the count of FAIL lines. Without opts.OnAbort it exits 2 on write
// error, port close, or timeout.
func RunSession(port serial.Port, opts Options) int {
	port.ResetInputBuffer()
	if _, err := port.Write(opts.Cmd); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return abort(opts, 0)
	}

	ignore := opts.IgnorePrefixes
	if ignore == nil {
		ignore = []string{"# progress"}
	}

	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(port)
		for sc.Scan() {
			lines <- strings.TrimSpace(sc.Text())
		}
		close(lines)
	}()

	deadline := time.After(opts.Timeout)
	quiet := time.NewTimer(10 * time.Second)
	defer quiet.Stop()

	started := opts.StartLine == "" && opts.IsStarted == nil && opts.NoReadyResend
	fails := 0
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				fmt.Println("port closed")
				return abort(opts, fails)
			}
			quiet.Reset(10 * time.Second)
			if opts.OnLine != nil && opts.OnLine(port, l) {
				continue
			}
			if l == "" || hasAnyPrefix(l, ignore) {
				continue
			}
			if !opts.NoReadyResend && l == "READY" {
				fmt.Println(l)
				if !started {
					_, _ = port.Write(opts.Cmd)
				}
				continue
			}
			switch {
			case opts.StartLine != "":
				fmt.Println(l)
				if l == opts.StartLine {
					started = true
				}
				if !started {
					continue
				}
			case opts.IsStarted != nil:
				if opts.IsStarted(l) {
					started = true
				}
				fmt.Println(l)
			default:
				started = true
				fmt.Println(l)
			}
			if strings.HasPrefix(l, "FAIL") {
				fails++
			}
			if l == "DONE" {
				return fails
			}
		case <-quiet.C:
			fmt.Println("# no output for 10s")
			quiet.Reset(10 * time.Second)
		case <-deadline:
			fmt.Println("TIMEOUT")
			return abort(opts, fails)
		}
	}
}

// abort ends a session that the DUT did not finish.
func abort(opts Options, fails int) int {
	if opts.OnAbort == nil {
		os.Exit(2)
	}
	opts.OnAbort()
	return fails + 1
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
