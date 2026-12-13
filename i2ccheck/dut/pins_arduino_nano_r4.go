//go:build tinygo && arduino_nano_r4

package main

import "machine"

var i2cBus = machine.I2C0
