// Command i2ccheck is the host side of the I2C hardware test. It reads
// results from the USB serial port of the device under test.
//
//	go run ./i2ccheck -port <dut-usb-port> [-timeout 2m] [-reset] [-esp32-reset]
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"go.bug.st/serial"
)

func main() {
	portName := flag.String("port", "", "USB serial port of the device under test")
	timeout := flag.Duration("timeout", 2*time.Minute, "give up after this long")
	resetTest := flag.Bool("reset", false, "run the CPUReset bus recovery test after the main suite")
	flag.BoolVar(&esp32Lines, "esp32-reset", false, "reset an ESP32 DUT through its auto-reset circuit, then keep DTR and RTS deasserted")
	flag.Parse()
	if *portName == "" {
		flag.Usage()
		os.Exit(2)
	}

	port, err := openPort(*portName, true)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	fails := runPortSession(port, 'g', *timeout)
	port.Close()

	if *resetTest {
		fmt.Println("RUN reset-recovery")
		start := time.Now()
		if err := triggerReset(*portName); err != nil {
			fmt.Printf("FAIL reset-trigger %v\n", err)
			fails++
		} else {
			time.Sleep(1500 * time.Millisecond)
			if err := waitPortAndRun(*portName, 'v', 30*time.Second); err != nil {
				fmt.Printf("FAIL reset-recovery %v\n", err)
				fails++
			}
		}
		fmt.Printf("END reset-recovery %dms\n", time.Since(start).Milliseconds())
	}

	if fails > 0 {
		os.Exit(1)
	}
}

func runPortSession(port serial.Port, cmd byte, timeout time.Duration) int {
	port.ResetInputBuffer()
	if _, err := port.Write([]byte{cmd}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(port)
		for sc.Scan() {
			lines <- strings.TrimSpace(sc.Text())
		}
		close(lines)
	}()

	deadline := time.After(timeout)
	quiet := time.NewTimer(10 * time.Second)
	started := false
	fails := 0
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				fmt.Println("port closed")
				os.Exit(2)
			}
			quiet.Reset(10 * time.Second)
			if l == "" || strings.HasPrefix(l, "# progress") {
				continue
			}
			if l == "READY" {
				fmt.Println(l)
				if !started {
					_, _ = port.Write([]byte{cmd})
				}
				continue
			}
			if isDUTLine(l) {
				started = true
			}
			fmt.Println(l)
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
			os.Exit(2)
		}
	}
}

func triggerReset(portName string) error {
	port, err := openPort(portName, false)
	if err != nil {
		return err
	}
	defer port.Close()
	port.ResetInputBuffer()

	if _, err := port.Write([]byte{'r'}); err != nil {
		return err
	}

	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(port)
		for sc.Scan() {
			lines <- strings.TrimSpace(sc.Text())
		}
		close(lines)
	}()

	deadline := time.After(5 * time.Second)
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				return nil
			}
			if l == "READY" {
				_, _ = port.Write([]byte{'r'})
				continue
			}
			if l == "# resetting" {
				fmt.Println(l)
				return nil
			}
		case <-deadline:
			return fmt.Errorf("timed out waiting for DUT reset")
		}
	}
}

func waitPortAndRun(portName string, cmd byte, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		port, err := openPort(portName, false)
		if err != nil {
			time.Sleep(250 * time.Millisecond)
			continue
		}
		fails := runPortSession(port, cmd, time.Until(deadline))
		port.Close()
		if fails > 0 {
			return fmt.Errorf("%d check(s) failed", fails)
		}
		return nil
	}
	return fmt.Errorf("timed out waiting for %s after reset", portName)
}

var esp32Lines bool

// openPort opens the DUT port. With -esp32-reset, DTR and RTS stay deasserted
// because an ESP32 Feather V2 reset itself during the stretch test with both asserted.
func openPort(name string, reset bool) (serial.Port, error) {
	port, err := serial.Open(name, &serial.Mode{BaudRate: 115200})
	if err != nil || !esp32Lines {
		return port, err
	}
	if reset {
		// Asserting RTS pulls EN low, as in esptool hard_reset (esp_pylib/serial_reset.py).
		port.SetDTR(false)
		port.SetRTS(true)
		time.Sleep(100 * time.Millisecond)
		port.SetRTS(false)
		return port, nil
	}
	port.SetRTS(false)
	port.SetDTR(false)
	return port, nil
}

// isDUTLine reports whether l came from the DUT firmware and not the ESP32
// ROM boot log printed after a reset.
func isDUTLine(l string) bool {
	for _, p := range []string{"RUN ", "PASS ", "FAIL ", "END ", "DONE", "#"} {
		if strings.HasPrefix(l, p) {
			return true
		}
	}
	return false
}
