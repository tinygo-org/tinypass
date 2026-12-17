//go:build tinygo && adafruit_esp32_feather_v2

package main

import "machine"

var i2cBus = machine.I2C0

// IO2 powers the STEMMA QT port and its I2C pull-ups.
// See https://learn.adafruit.com/adafruit-esp32-feather-v2/pinouts
func init() {
	machine.NEOPIXEL_I2C_POWER.Configure(machine.PinConfig{Mode: machine.PinOutput})
	machine.NEOPIXEL_I2C_POWER.High()
}
