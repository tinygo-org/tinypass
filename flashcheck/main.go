// Command flashcheck is the host side of the machine.Flash test. It runs the
// cases on the board one by one, see README.md.
package main

import (
	"bytes"
	"errors"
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

const (
	caseTimeout    = time.Minute
	readyTimeout   = 2 * time.Second // the board prints READY every 0.3 s
	connectTimeout = 15 * time.Second
)

func main() {
	portName := flag.String("port", "", "USB serial port of the board (required)")
	esp32 := flag.Bool("esp32-reset", false, "reset an ESP32 board through DTR and RTS after a crash")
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
	open := func() (serial.Port, error) {
		return serial.Open(*portName, &serial.Mode{BaudRate: 115200})
	}
	ran, failed := runAll(open, names, cmd, *esp32)
	fmt.Print(summary(names, ran, failed))
	switch {
	case ran < len(names):
		os.Exit(2)
	case len(failed) > 0:
		os.Exit(1)
	}
}

// runAll runs the cases one by one, also after a crash. A case passes only if
// the board is ready again after it. It stops when the board does not come back.
func runAll(open func() (serial.Port, error), names []string, cmd string, esp32 bool) (ran int, failed []string) {
	port, _, err := connect(open, esp32)
	for _, name := range names {
		if err != nil {
			fmt.Println("the board does not answer:", err)
			return ran, failed
		}
		ran++
		passed := runCase(port, cmd, name)
		port.Close()
		var reset bool
		port, reset, err = connect(open, esp32)
		if passed && (reset || err != nil) {
			fmt.Println("the board stopped after", name)
			passed = false
		}
		if !passed {
			failed = append(failed, name)
		}
	}
	if err == nil {
		port.Close()
	}
	return ran, failed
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
// case. A board that restarts during the case fails it. If the board does not end
// the case, it prints the last call that the board reported.
func runCase(port serial.Port, cmd, name string) bool {
	running, passed, ended, restarted := false, false, false, false
	last := ""
	fails := host.RunSession(port, host.Options{
		Cmd:     []byte("\n" + cmd + name + "\n"),
		Timeout: caseTimeout,
		OnAbort: func() {
			if last != "" {
				fmt.Println("last call:", last)
			}
		},
		IsStarted: func(line string) bool { return line == "RUN "+name },
		// RunSession repeats the command for each READY, so a short case can run
		// twice. Its second output belongs to no session and is skipped here.
		OnLine: func(_ serial.Port, line string) bool {
			switch {
			case line == "RUN "+name:
				restarted = running // a case starts twice only after a restart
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
	return running && passed && !restarted && fails == 0
}

// connect opens the port and waits until the board is ready. It resets an ESP32
// board that is not, and reports that. A native USB port can be away for a moment.
func connect(open func() (serial.Port, error), esp32 bool) (port serial.Port, reset bool, err error) {
	for deadline := time.Now().Add(connectTimeout); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if port, err = open(); err != nil {
			continue
		}
		if waitReady(port) {
			return port, reset, nil
		}
		err = errors.New("no READY")
		if esp32 {
			resetESP32(port)
			reset = true
		}
		port.Close()
	}
	return nil, reset, err
}

func waitReady(port serial.Port) bool {
	port.SetReadTimeout(100 * time.Millisecond)
	defer port.SetReadTimeout(serial.NoTimeout)
	var seen []byte
	buf := make([]byte, 256)
	for deadline := time.Now().Add(readyTimeout); time.Now().Before(deadline); {
		n, err := port.Read(buf)
		if err != nil {
			return false
		}
		seen = append(seen, buf[:n]...)
		if bytes.Contains(seen, []byte("READY")) {
			return true
		}
	}
	return false
}

// resetESP32 works with a USB serial chip and with the USB controller of the
// ESP32 chips, see ESP32-C3 TRM v1.4, table 30.4-2.
func resetESP32(port serial.Port) {
	// RTS without DTR resets the chip.
	port.SetDTR(false)
	port.SetRTS(false)
	port.SetRTS(true)
	time.Sleep(200 * time.Millisecond)
	port.SetRTS(false)
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: flashcheck -port <usb-port> [flags] [case ...]")
	flag.PrintDefaults()
	fmt.Fprintln(os.Stderr, "cases:")
	for _, c := range checks.Cases {
		fmt.Fprintf(os.Stderr, "  %-10s %s\n", c.Name, c.Info)
	}
}

// selectCases returns the named cases in the order of checks.Cases, or all.
func selectCases(args []string) ([]string, error) {
	var names []string
	for _, c := range checks.Cases {
		if slices.Contains(args, c.Name) || len(args) == 0 {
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
