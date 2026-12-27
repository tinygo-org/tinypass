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

// Println waits until USB CDC has sent the line. It sends from interrupts, and a
// line before a crash would be lost.
func (console) Println(line string) {
	println(line)
	if s, ok := any(machine.Serial).(interface{ Flush() }); ok {
		s.Flush()
	}
}

func main() {
	checks.Serve(console{}, machine.Flash)
}
