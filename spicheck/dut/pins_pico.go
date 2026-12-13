//go:build tinygo && pico

package main

import "machine"

var (
	spiBus = machine.SPI0
	csPin  = machine.GP17
)
