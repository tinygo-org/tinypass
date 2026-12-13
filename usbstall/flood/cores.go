//go:build tinygo && scheduler.cores

package main

import "machine"

// pinReader moves the main loop to core 1. The USB interrupt stays on core 0,
// so every receive handoff between the interrupt and the reader crosses cores.
func pinReader() { machine.AssignCore(1) }

// pinWriter spreads the writers over both cores so they call Write at the same time.
func pinWriter(id int) { machine.AssignCore(id % 2) }

func currentCore() int { return machine.CurrentCore() }
