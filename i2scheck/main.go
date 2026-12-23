// Command i2scheck is the host side of the I2S hardware test. It reads
// results from the USB serial port of the device under test.
//
//	go run ./i2scheck -port <dut-usb-port> [-timeout 2m] [-duplex] [-mclk]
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
	duplex := flag.Bool("duplex", false, "also run the full-duplex loopback group (requires SDI wired to peer GP5)")
	mclk := flag.Bool("mclk", false, "also run the main clock output group (requires MCK wired to peer GP6)")
	flag.Parse()
	if *portName == "" {
		flag.Usage()
		os.Exit(2)
	}

	cmdByte := byte('g')
	switch {
	case *duplex && *mclk:
		cmdByte = 'a'
	case *duplex:
		cmdByte = 'd'
	case *mclk:
		cmdByte = 'm'
	}
	host.Run(host.Options{
		PortName:  *portName,
		Cmd:       []byte{cmdByte},
		Timeout:   *timeout,
		StartLine: "RUN ping",
	})
}
