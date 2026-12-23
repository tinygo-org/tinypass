//go:build tinygo && adafruit_esp32_feather_v2

package dut

import "machine"

// DefaultUART is bridged to USB. UART2 is on the TX and RX pins.
var Link = machine.UART2

func LinkPins(c machine.UARTConfig) machine.UARTConfig {
	c.TX = machine.UART2_TX_PIN
	c.RX = machine.UART2_RX_PIN
	return c
}
