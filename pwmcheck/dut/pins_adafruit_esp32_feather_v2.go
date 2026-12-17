//go:build tinygo && adafruit_esp32_feather_v2

package main

import "machine"

var (
	pwmPrimary     pwmPeripheral = machine.PWM0
	pwmPrimaryPin                = machine.A0
	pwmPrimaryName               = "PWM0/A0"

	pwmSecondary     pwmPeripheral = machine.PWM1
	pwmSecondaryPin                = machine.A1
	pwmSecondaryName               = "PWM1/A1"

	markerPin = machine.IO27
)
