//go:build tinygo && pico

package main

import "machine"

type reader interface{ ReadByte() (byte, error) }
type writer interface{ WriteByte(byte) error }

// DefaultUART is on GP0 and GP1. The USB console goes to the host.
func ports() (reader, writer) {
	return machine.DefaultUART, machine.Serial
}
