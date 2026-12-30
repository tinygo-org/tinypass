//go:build tinygo && !adafruit_esp32_feather_v2 && !xiao_esp32c3

package main

import "machine"

func spiPins(c machine.SPIConfig) machine.SPIConfig { return c }
