// Command pwmcheck is the host side of the PWM hardware test. It reads
// results from the USB serial port of the device under test.
//
//	go run ./pwmcheck -port <dut-usb-port> [-timeout 2m] [-secondary]
package main

import (
	"flag"
	"os"
	"time"

	"github.com/tinygo-org/tinypass/internal/host"
)

func main() {
	portName := flag.String("port", "", "USB serial port of the device under test")
	timeout := flag.Duration("timeout", 2*time.Minute, "give up after this long")
	secondary := flag.Bool("secondary", false, "test the secondary PWM pin (e.g. 16-bit timer)")
	flag.Parse()
	if *portName == "" {
		flag.Usage()
		os.Exit(2)
	}

	cmd := []byte{'g'}
	if *secondary {
		cmd = []byte{'2'}
	}
	host.Run(host.Options{
		PortName: *portName,
		Cmd:      cmd,
		Timeout:  *timeout,
	})
}
