//go:build tinygo && xiao_esp32c3

package main

import "machine"

var (
	pwmPrimary     pwmPeripheral = machine.PWM0
	pwmPrimaryPin                = machine.D1
	pwmPrimaryName               = "PWM0/D1"

	pwmSecondary     pwmPeripheral = machine.PWM1
	pwmSecondaryPin                = machine.D2
	pwmSecondaryName               = "PWM1/D2"

	markerPin = machine.D0
)
