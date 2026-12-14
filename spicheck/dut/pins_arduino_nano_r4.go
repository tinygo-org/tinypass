//go:build tinygo && arduino_nano_r4

package main

import "machine"

var (
	spiBus = machine.SPI0
	csPin  = machine.D10
)
