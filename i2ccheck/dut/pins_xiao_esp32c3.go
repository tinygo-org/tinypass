//go:build tinygo && xiao_esp32c3

package main

import "machine"

var i2cBus = machine.I2C0
