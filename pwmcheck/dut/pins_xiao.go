//go:build tinygo && xiao

package main

import "machine"

var (
	pwmPrimary     pwmPeripheral = machine.TCC0
	pwmPrimaryPin                = machine.D1
	pwmPrimaryName               = "TCC0/D1"

	pwmSecondary     pwmPeripheral = machine.TCC1
	pwmSecondaryPin                = machine.D2
	pwmSecondaryName               = "TCC1/D2"

	markerPin = machine.D0
)
