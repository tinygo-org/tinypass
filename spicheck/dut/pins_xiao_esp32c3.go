//go:build tinygo && xiao_esp32c3

package main

import "machine"

var (
	spiBus = machine.SPI0
	csPin  = machine.D3
)

func spiPins(c machine.SPIConfig) machine.SPIConfig {
	c.SCK = machine.SPI_SCK_PIN
	c.SDO = machine.SPI_SDO_PIN
	c.SDI = machine.SPI_SDI_PIN
	return c
}
