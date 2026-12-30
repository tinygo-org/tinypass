//go:build tinygo && (esp32c3 || esp32c5 || esp32c6 || esp32p4)

package main

import "machine"

func spiBus() (baudSetter, bool) {
	b, ok := any(machine.SPI2).(baudSetter)
	return b, ok
}

func configureSPI() error {
	return machine.SPI2.Configure(machine.SPIConfig{SCK: machine.NoPin, SDO: machine.NoPin, SDI: machine.NoPin})
}
