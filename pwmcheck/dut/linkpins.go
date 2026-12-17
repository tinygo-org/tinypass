//go:build tinygo && !adafruit_esp32_feather_v2

package main

import "machine"

func linkPins(c machine.UARTConfig) machine.UARTConfig { return c }
