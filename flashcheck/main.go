// Command flashcheck is the host side of the machine.Flash test. It runs the
// cases on the board one by one, see README.md.
package main

import (
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/tinygo-org/tinypass/flashcheck/checks"
	"github.com/tinygo-org/tinypass/internal/host"
	"go.bug.st/serial"
)

func main() {
	portName := flag.String("port", "", "USB serial port of the board (required)")
	wrong := flag.Bool("wrong", false, "let each case expect one wrong value, so that every case must fail")
	flag.Usage = usage
	flag.Parse()

	names, err := selectCases(flag.Args())
	if err == nil && *portName == "" {
		err = fmt.Errorf("missing -port")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		flag.Usage()
		os.Exit(2)
	}

	cmd := checks.CmdRun
	if *wrong {
		cmd = checks.CmdWrong
	}
	var failed []string
	for i, name := range names {
		port, err := serial.Open(*portName, &serial.Mode{BaudRate: 115200})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		onTimeout := func(last string) {
			if last != "" {
				fmt.Println("last call:", last)
			}
			fmt.Print(summary(names, i+1, append(failed, name)))
		}
		if !runCase(port, cmd, name, onTimeout) {
			failed = append(failed, name)
		}
		port.Close()
	}
	fmt.Print(summary(names, len(names), failed))
	if len(failed) > 0 {
		os.Exit(1)
	}
}

// summary counts the cases that passed and lists the others. Only the first ran
// cases were started.
func summary(names []string, ran int, failed []string) string {
	s := fmt.Sprintf("%d of %d cases passed\n", ran-len(failed), len(names))
	if len(failed) > 0 {
		s += "not passed: " + strings.Join(failed, " ") + "\n"
	}
	if ran < len(names) {
		s += "not run: " + strings.Join(names[ran:], " ") + "\n"
	}
	return s
}

// runCase returns true if the board printed a PASS line and no FAIL line for this
// case. If the board does not end the case, it calls onTimeout with the last call
// that the board reported, and the program exits.
func runCase(port serial.Port, cmd, name string, onTimeout func(last string)) bool {
	running, passed, ended := false, false, false
	last := ""
	fails := host.RunSession(port, host.Options{
		Cmd:       []byte("\n" + cmd + name + "\n"),
		Timeout:   time.Minute,
		OnTimeout: func() { onTimeout(last) },
		IsStarted: func(line string) bool { return line == "RUN "+name },
		// RunSession repeats the command for each READY, so a short case can run
		// twice. Its second output belongs to no session and is skipped here.
		OnLine: func(_ serial.Port, line string) bool {
			switch {
			case line == "RUN "+name:
				running = true
			case running && strings.HasPrefix(line, checks.Progress):
				last = strings.TrimPrefix(line, checks.Progress)
			case strings.HasPrefix(line, "PASS "+name+" "):
				passed = true
			case strings.HasPrefix(line, "END "+name+" "):
				ended = true
			case line == "UNKNOWN "+name:
				running, ended = true, true
			}
			return line != "READY" && !running || line == checks.Done && !ended
		},
	})
	return running && passed && fails == 0
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: flashcheck -port <usb-port> [flags] [case ...]")
	flag.PrintDefaults()
	fmt.Fprintln(os.Stderr, "cases:")
	for _, c := range checks.Cases {
		note := ""
		if c.OnRequest {
			note = " (runs only when named, see README.md)"
		}
		fmt.Fprintf(os.Stderr, "  %-10s %s%s\n", c.Name, c.Info, note)
	}
}

// selectCases returns the named cases in the order of checks.Cases, or all
// that are safe to run.
func selectCases(args []string) ([]string, error) {
	var names []string
	for _, c := range checks.Cases {
		if slices.Contains(args, c.Name) || len(args) == 0 && !c.OnRequest {
			names = append(names, c.Name)
		}
	}
	for _, a := range args {
		if !slices.Contains(names, a) {
			return nil, fmt.Errorf("unknown case %q", a)
		}
	}
	return names, nil
}
