//go:build tinygo && !rp2350

package main

import "machine"

const hasPadHold = false

func holdHigh(machine.Pin) {}
