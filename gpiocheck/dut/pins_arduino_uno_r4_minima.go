//go:build tinygo && arduino_uno_r4_minima

package main

import "machine"

var (
	boardName = "arduino-uno-r4-minima"
	edge1Pin  = machine.D2
	edge2Pin  = machine.D3
	respPin   = machine.D4

	// D3 (P1_04) and A4 (P1_01) share IRQ1 on UNO R4 Minima.
	hasConflict   = true
	conflictOwner = machine.D3
	conflictPin   = machine.A4
	conflictMask  = uint8(maskOut2)
)
