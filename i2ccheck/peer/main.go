//go:build tinygo && (avr || rp2040)

// Peer firmware for i2ccheck. Runs the I2C target at address 0x42 and a
// command server on the control UART at 115200 baud. peer_avr.go and
// peer_rp2040.go hold the hardware specific parts.
//
// Commands:
//
//	'P'        reply 'K'
//	'S'        reply 'S', lastTxCount8, lastTxNack8, lastWriteCount8
//	'L' hold8  pull the fault pin low if hold!=0, release high-Z if 0; reply 'K'
//	'D' n8     drop off I2C bus after n data bytes of next write; reply 'K'
//	'E'        re-enable the I2C target cleanly; reply 'K'
//	'H'        stretch and shift 0x00 on next read for DUT reset test; reply 'K'
//	'T' n8     stretch SCL for n*10 ms before the first byte of the next read; reply 'K'
//	'B' n8     reply 'K', then START, hold SCL low n ms, STOP
//	'R'        reply 'R', repeated START count of the last transfer, or 0xFF if unknown
package main

import (
	"machine"
	"time"
)

const (
	ctrlBaud = 115200
	twiAddr  = 0x42
)

var (
	uart = machine.DefaultUART

	ram            [32]byte
	regPtr         uint8
	expectReg      = true
	wroteData      bool
	lastWriteCount uint8
	lastTxCount    uint8
	lastTxNack     uint8
	dropAfter      uint8
	holdNextRead   bool
	stretchTicks   uint8
)

func idByte(i uint8) byte {
	return byte(0xA0 + i)
}

func readReg(r uint8) byte {
	switch {
	case r < 0x10:
		return idByte(r)
	case r >= 0x10 && r < 0x30:
		return ram[r-0x10]
	case r == 0x30:
		return lastWriteCount
	default:
		return 0xFF
	}
}

func resetState() {
	dropAfter = 0
	holdNextRead = false
	stretchTicks = 0
	expectReg = true
}

// gotByte handles a byte written by the controller. It reports whether the
// peer should drop off the bus now.
func gotByte(b byte) bool {
	if expectReg {
		regPtr = b
		expectReg = false
		wroteData = false
		return false
	}
	if !wroteData {
		lastWriteCount = 0
		wroteData = true
	}
	if regPtr >= 0x10 && regPtr < 0x30 {
		ram[regPtr-0x10] = b
	}
	regPtr++
	lastWriteCount++
	if dropAfter > 0 && lastWriteCount >= dropAfter {
		dropAfter = 0
		return true
	}
	return false
}

// nextReadByte returns the next byte to send to the controller.
func nextReadByte() byte {
	b := readReg(regPtr)
	regPtr++
	lastTxCount++
	return b
}

func readByte() (byte, bool) {
	for i := 0; i < idleSpins; i++ {
		servicePeer()
		if b, err := uart.ReadByte(); err == nil {
			return b, true
		}
	}
	return 0, false
}

func busyWait(d time.Duration) {
	start := time.Now()
	for time.Since(start) < d {
	}
}

func main() {
	peerInit()
	uart.Configure(machine.UARTConfig{BaudRate: ctrlBaud})
	enablePeer()

	for {
		servicePeer()
		cmd, err := uart.ReadByte()
		if err != nil {
			continue
		}
		switch cmd {
		case 'P':
			uart.WriteByte('K')
		case 'S':
			uart.WriteByte('S')
			uart.WriteByte(lastTxCount)
			uart.WriteByte(lastTxNack)
			uart.WriteByte(lastWriteCount)
		case 'L':
			hold, ok := readByte()
			if !ok {
				break
			}
			setFaultLow(hold != 0)
			uart.WriteByte('K')
		case 'D':
			n, ok := readByte()
			if !ok {
				break
			}
			if n == 0 {
				enablePeer()
			} else {
				dropAfter = n
			}
			uart.WriteByte('K')
		case 'E':
			enablePeer()
			uart.WriteByte('K')
		case 'H':
			holdNextRead = true
			uart.WriteByte('K')
		case 'T':
			n, ok := readByte()
			if !ok {
				break
			}
			stretchTicks = n
			uart.WriteByte('K')
		case 'B':
			n, ok := readByte()
			if !ok {
				break
			}
			uart.WriteByte('K')
			holdBusBusy(n)
		case 'R':
			uart.WriteByte('R')
			uart.WriteByte(restartCount())
		}
	}
}
