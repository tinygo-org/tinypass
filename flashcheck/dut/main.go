//go:build tinygo

// DUT firmware for the flash test. It erases and writes the area of
// machine.Flash and nothing else.
package main

import (
	"machine"

	"github.com/tinygo-org/tinypass/flashcheck/checks"
)

type console struct{}

func (console) ReadByte() (byte, error) {
	return machine.Serial.ReadByte()
}

func (console) Println(line string) {
	println(line)
}

func main() {
	checks.Serve(console{}, machine.Flash)
}
