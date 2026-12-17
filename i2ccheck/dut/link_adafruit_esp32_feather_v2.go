//go:build tinygo && adafruit_esp32_feather_v2

package main

import "machine"

// DefaultUART is bridged to USB. UART2 is on the TX and RX pins.
var link = machine.UART2

func linkPins(c machine.UARTConfig) machine.UARTConfig {
	c.TX = machine.UART2_TX_PIN
	c.RX = machine.UART2_RX_PIN
	return c
}
