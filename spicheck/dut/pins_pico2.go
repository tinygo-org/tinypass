//go:build tinygo && pico2

package main

import "machine"

var (
	spiBus = machine.SPI0
	csPin  = machine.GP17
)
