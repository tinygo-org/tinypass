//go:build tinygo

// Package peer provides common UART and timer helpers for tinypass peers.
package peer

import (
	"machine"
	"time"

	"github.com/tinygo-org/tinypass/internal/frame"
)

const CtrlBaud = 115200

var UART = machine.DefaultUART

// frameGap drops a partial frame after the link is idle this long. A whole
// frame takes under 2 ms at CtrlBaud.
const frameGap = 20 * time.Millisecond

var (
	parser   frame.Parser
	lastByte time.Time
)

// Poll reads one byte from the link and returns a command when the byte
// completes a frame. Bytes outside a valid frame are dropped.
func Poll() (*frame.Frame, bool) {
	b, err := UART.ReadByte()
	if err != nil {
		if parser.Busy() && time.Since(lastByte) > frameGap {
			parser.Reset()
		}
		return nil, false
	}
	lastByte = time.Now()
	return parser.Feed(b)
}

func Configure() {
	UART.Configure(machine.UARTConfig{BaudRate: CtrlBaud})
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
