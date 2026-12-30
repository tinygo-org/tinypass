//go:build tinygo && xiao_esp32c3

package main

import "machine"

var (
	i2sBus = &machine.I2S0
	sckPin = machine.D2
	wsPin  = machine.D3
	sdoPin = machine.D4
	sdiPin = machine.D5
)
