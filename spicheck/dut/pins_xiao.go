//go:build tinygo && xiao

package main

import "machine"

var (
	spiBus = machine.SPI0
	csPin  = machine.D3
)
