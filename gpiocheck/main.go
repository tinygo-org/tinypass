// Command gpiocheck is the host side of the GPIO interrupt hardware test.
// It reads results from the USB serial port of the device under test.
//
//	go run ./gpiocheck -port <dut-usb-port> [-timeout 2m]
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
	flag.Parse()
	if *portName == "" {
		flag.Usage()
		os.Exit(2)
	}

	host.Run(host.Options{
		PortName:       *portName,
		Cmd:            []byte{'g'},
		Timeout:        *timeout,
		IgnorePrefixes: []string{"# load"},
	})
}
