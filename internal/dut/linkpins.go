//go:build tinygo && !adafruit_esp32_feather_v2

package dut

import "machine"

func LinkPins(c machine.UARTConfig) machine.UARTConfig { return c }
