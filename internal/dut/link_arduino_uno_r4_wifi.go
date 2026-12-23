//go:build tinygo && arduino_uno_r4_wifi

package dut

import "machine"

// DefaultUART is bridged to USB. UART2 is on the D0 and D1 pins.
var Link = machine.UART2
