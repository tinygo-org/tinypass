//go:build tinygo && adafruit_esp32_feather_v2

package main

import "machine"

var (
	spiBus = machine.SPI2
	csPin  = machine.IO33
)

// The ESP32 SPI driver has no default pins.
func spiPins(c machine.SPIConfig) machine.SPIConfig {
	c.SCK = machine.SPI_SCK_PIN
	c.SDO = machine.SPI_SDO_PIN
	c.SDI = machine.SPI_SDI_PIN
	return c
}
