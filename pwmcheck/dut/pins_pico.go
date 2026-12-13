//go:build tinygo && pico

package main

import "machine"

var (
	pwmPrimary     pwmPeripheral = machine.PWM1
	pwmPrimaryPin                = machine.GP2
	pwmPrimaryName               = "PWM1/GP2"

	pwmSecondary     pwmPeripheral = machine.PWM2
	pwmSecondaryPin                = machine.GP4
	pwmSecondaryName               = "PWM2/GP4"

	markerPin = machine.GP6
)
