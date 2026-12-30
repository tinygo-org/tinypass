//go:build tinygo && esp32

package main

import "machine"

func spiBus() (baudSetter, bool) {
	b, ok := any(machine.SPI2).(baudSetter)
	return b, ok
}

func configureSPI() error {
	return machine.SPI2.Configure(machine.SPIConfig{SCK: machine.NoPin, SDO: machine.NoPin, SDI: machine.NoPin})
}
