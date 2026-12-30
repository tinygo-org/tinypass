//go:build tinygo && pico2

package main

import "machine"

var (
	boardName = "pico2"
	edge1Pin  = machine.GP3
	edge2Pin  = machine.GP4
	respPin   = machine.GP6

	hasConflict   = false
	conflictOwner = machine.NoPin
	conflictPin   = machine.NoPin
	conflictMask  = uint8(0)
)
