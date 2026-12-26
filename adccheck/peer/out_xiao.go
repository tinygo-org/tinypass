//go:build tinygo && xiao

package main

import "machine"

const (
	outputKind = "dac"
	outputMax  = 1023
	supplyMV   = 3300
)

var refPin = machine.D1

func initOutput() {
	machine.A0.Configure(machine.PinConfig{Mode: machine.PinAnalog})
	machine.DAC0.Configure(machine.DACConfig{})
	setOutput(0)
}

// DAC.Set takes a 16-bit value and keeps the top 10 bits.
func setOutput(v uint32) {
	machine.DAC0.Set(uint16(v << 6))
}
