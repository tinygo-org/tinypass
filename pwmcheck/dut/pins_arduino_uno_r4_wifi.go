//go:build tinygo && arduino_uno_r4_wifi

package main

import "machine"

var (
	pwmPrimary     pwmPeripheral = machine.PWM1
	pwmPrimaryPin                = machine.D3
	pwmPrimaryName               = "PWM1/D3(32-bit)"

	pwmSecondary     pwmPeripheral = machine.PWM7
	pwmSecondaryPin                = machine.D9
	pwmSecondaryName               = "PWM7/D9(16-bit)"

	markerPin = machine.D4
)
