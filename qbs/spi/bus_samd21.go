//go:build tinygo && sam && atsamd21

package main

import "machine"

func spiBus() (baudSetter, bool) {
	b, ok := any(machine.SPI0).(baudSetter)
	return b, ok
}

func configureSPI() error { return machine.SPI0.Configure(machine.SPIConfig{}) }
