//go:build tinygo && arduino_nano_r4

package main

import "machine"

var (
	boardName = "arduino-nano-r4"
	edge1Pin  = machine.D2
	edge2Pin  = machine.D3
	respPin   = machine.D4

	// D3 (P1_04) and A4 (P1_01) share IRQ1 on Nano R4.
	hasConflict   = true
	conflictOwner = machine.D3
	conflictPin   = machine.A4
	conflictMask  = uint8(maskOut2)
)
