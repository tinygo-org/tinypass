//go:build tinygo && arduino_uno_r4_wifi

package main

import "machine"

var (
	spiBus = machine.SPI0
	csPin  = machine.D10
)
