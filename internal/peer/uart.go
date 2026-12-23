//go:build tinygo

// Package peer provides common UART and timer helpers for tinypass peers.
package peer

import "machine"

const CtrlBaud = 115200

var UART = machine.DefaultUART

func Configure() {
	UART.Configure(machine.UARTConfig{BaudRate: CtrlBaud})
}

func ReadU16() (uint16, bool) {
	b0, ok := ReadByte()
	if !ok {
		return 0, false
	}
	b1, ok := ReadByte()
	if !ok {
		return 0, false
	}
	return uint16(b0) | uint16(b1)<<8, true
}

func ReadU32() (uint32, bool) {
	lo, ok := ReadU16()
	if !ok {
		return 0, false
	}
	hi, ok := ReadU16()
	if !ok {
		return 0, false
	}
	return uint32(lo) | uint32(hi)<<16, true
}

func WriteByte(b byte) {
	UART.WriteByte(b)
}

func WriteU16(v uint16) {
	UART.WriteByte(byte(v))
	UART.WriteByte(byte(v >> 8))
}

func WriteU32(v uint32) {
	UART.WriteByte(byte(v))
	UART.WriteByte(byte(v >> 8))
	UART.WriteByte(byte(v >> 16))
	UART.WriteByte(byte(v >> 24))
}
