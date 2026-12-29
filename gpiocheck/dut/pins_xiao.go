//go:build tinygo && xiao

package main

import "machine"

var (
	boardName = "xiao"
	edge1Pin  = machine.D0
	edge2Pin  = machine.D1
	respPin   = machine.D2

	// D0 (PA02) and the RX LED (PA18) share EXTINT2.
	hasConflict   = true
	conflictOwner = machine.D0
	conflictPin   = machine.LED_RXL
	conflictMask  = uint8(maskOut1)
)
