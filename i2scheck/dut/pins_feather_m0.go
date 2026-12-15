//go:build tinygo && feather_m0

package main

import "machine"

// Explicit SAMD21 I2S0 pins because board_feather-m0.go leaves I2S_WS_PIN as NoPin.
var (
	i2sBus = machine.I2S0
	sckPin = machine.PA10 // D1 (I2S SCK0)
	wsPin  = machine.PA11 // D0 (I2S FS0)
	sdoPin = machine.PA08 // D4 (I2S SD1)
	sdiPin = machine.PA08 // D4 (half-duplex)
)
