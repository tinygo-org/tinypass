//go:build tinygo && arduino_uno_r4_wifi

package main

import "machine"

var (
	boardName = "arduino-uno-r4-wifi"
	edge1Pin  = machine.D2
	edge2Pin  = machine.D3
	respPin   = machine.D4

	// D2 (P1_04) and A4 (P1_01) share IRQ1 on UNO R4 WiFi.
	hasConflict   = true
	conflictOwner = machine.D2
	conflictPin   = machine.A4
	conflictMask  = uint8(maskOut1)
)
