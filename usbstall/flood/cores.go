//go:build tinygo && scheduler.cores

package main

import "machine"

// pinReader moves the main loop to core 1. The USB interrupt stays on core 0,
// so every receive handoff between the interrupt and the reader crosses cores.
func pinReader() { machine.AssignCore(1) }

func currentCore() int { return machine.CurrentCore() }
