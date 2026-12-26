//go:build tinygo && adafruit_esp32_feather_v2

package main

import "machine"

var (
	boardName = "adafruit-esp32-feather-v2"
	edge1Pin  = machine.A0
	edge2Pin  = machine.A1
	respPin   = machine.IO27

	hasConflict   = false
	conflictOwner = machine.NoPin
	conflictPin   = machine.NoPin
	conflictMask  = uint8(0)
)
