// Command uartstress is the host side of the UART stress test. It reads
// results from the USB serial port of the device under test.
//
//	go run ./uartstress -port <dut-usb-port> [-timeout 5m] [-soak 60s]
package main

import (
	"flag"
	"os"
	"time"

	"github.com/tinygo-org/tinypass/internal/host"
	"go.bug.st/serial"
)

func main() {
	portName := flag.String("port", "", "USB serial port of the device under test")
	timeout := flag.Duration("timeout", 5*time.Minute, "give up after this long")
	soak := flag.Duration("soak", 0, "run a soak of this length instead of the full suite")
	flag.Parse()
	if *portName == "" {
		flag.Usage()
		os.Exit(2)
	}

	cmd := []byte{'g'}
	if *soak > 0 {
		n := int(*soak / (5 * time.Second))
		cmd = []byte{'s', byte(min(max(n, 1), 255))}
	}

	var loadStop chan struct{}
	host.Run(host.Options{
		PortName:      *portName,
		Cmd:           cmd,
		Timeout:       *timeout,
		NoReadyResend: true,
		OnLine: func(port serial.Port, l string) bool {
			switch l {
			case "# load start":
				if loadStop == nil {
					loadStop = make(chan struct{})
					go flood(port, loadStop)
				}
				return true
			case "# load stop":
				if loadStop != nil {
					close(loadStop)
					loadStop = nil
				}
				return true
			}
			return false
		},
	})
}

// flood writes to the device as fast as it will accept data until stop is
// closed. The bytes are ignored by the device.
func flood(port serial.Port, stop chan struct{}) {
	buf := make([]byte, 64)
	for i := range buf {
		buf[i] = 0xAA
	}
	for {
		select {
		case <-stop:
			return
		default:
			if _, err := port.Write(buf); err != nil {
				return
			}
		}
	}
}
