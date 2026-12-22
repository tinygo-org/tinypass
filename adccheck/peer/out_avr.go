//go:build tinygo && (arduino_uno || arduino_nano)

package main

import "machine"

const (
	outputKind = "pwm"
	outputMax  = 255
	supplyMV   = 5000
)

var refPin = machine.D2

var pwmChannel uint8

// Timer2 with prescaler 1 runs fast PWM at 62.5 kHz on D3 (OC2B).
func initOutput() {
	machine.Timer2.Configure(machine.PWMConfig{})
	pwmChannel, _ = machine.Timer2.Channel(machine.D3)
	setOutput(0)
}

func setOutput(v uint32) {
	machine.Timer2.Set(pwmChannel, v)
}
