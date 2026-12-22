//go:build tinygo && arduino_uno_r4_minima

package main

import "machine"

// AVCC_MEASURE_PIN reads AVCC0 through an 8.33:1 divider on the board.
var (
	refPin = machine.A1
	sigPin = machine.A2
	hizPin = machine.AVCC_MEASURE_PIN
)
