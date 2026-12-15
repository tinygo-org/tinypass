// Command i2scheck is the host side of the I2S hardware test. It reads
// results from the USB serial port of the device under test.
//
//	go run ./i2scheck -port <dut-usb-port> [-timeout 2m] [-duplex] [-mclk]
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
	duplex := flag.Bool("duplex", false, "also run the full-duplex loopback group (requires SDI wired to peer GP5)")
	mclk := flag.Bool("mclk", false, "also run the main clock output group (requires MCK wired to peer GP6)")
	flag.Parse()
	if *portName == "" {
		flag.Usage()
		os.Exit(2)
	}

	port, err := serial.Open(*portName, &serial.Mode{BaudRate: 115200})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	defer port.Close()
	port.ResetInputBuffer()

	cmdByte := byte('g')
	switch {
	case *duplex && *mclk:
		cmdByte = 'a'
	case *duplex:
		cmdByte = 'd'
	case *mclk:
		cmdByte = 'm'
	}
	cmd := []byte{cmdByte}
	if _, err := port.Write(cmd); err != nil {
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

	deadline := time.After(*timeout)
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
					_, _ = port.Write(cmd)
				}
				continue
			}
			fmt.Println(l)
			// Output from a run that started before this host is not counted.
			if l == "RUN ping" {
				started = true
			}
			if !started {
				continue
			}
			if strings.HasPrefix(l, "FAIL") {
				fails++
			}
			if l == "DONE" {
				if fails > 0 {
					os.Exit(1)
				}
				return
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
