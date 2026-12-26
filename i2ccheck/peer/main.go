//go:build tinygo && (avr || rp2040)

// Peer firmware for i2ccheck. Runs the I2C target at address 0x42 and a
// command server on the control UART at 115200 baud. peer_avr.go and
// peer_rp2040.go hold the hardware specific parts.
//
// Commands arrive in frames, see internal/frame:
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
	"time"

	"github.com/tinygo-org/tinypass/internal/peer"
)

const twiAddr = 0x42

var (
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

func busyWait(d time.Duration) {
	start := time.Now()
	for time.Since(start) < d {
	}
}

func main() {
	peerInit()
	peer.Configure()
	enablePeer()

	for {
		servicePeer()
		f, ok := peer.Poll()
		if !ok {
			continue
		}
		switch f.Cmd {
		case 'P':
			peer.WriteByte('K')
		case 'S':
			peer.WriteByte('S')
			peer.WriteByte(lastTxCount)
			peer.WriteByte(lastTxNack)
			peer.WriteByte(lastWriteCount)
		case 'L':
			hold, ok := f.Byte()
			if !ok {
				break
			}
			setFaultLow(hold != 0)
			peer.WriteByte('K')
		case 'D':
			n, ok := f.Byte()
			if !ok {
				break
			}
			if n == 0 {
				enablePeer()
			} else {
				dropAfter = n
			}
			peer.WriteByte('K')
		case 'E':
			enablePeer()
			peer.WriteByte('K')
		case 'H':
			holdNextRead = true
			peer.WriteByte('K')
		case 'T':
			n, ok := f.Byte()
			if !ok {
				break
			}
			stretchTicks = n
			peer.WriteByte('K')
		case 'B':
			n, ok := f.Byte()
			if !ok {
				break
			}
			peer.WriteByte('K')
			holdBusBusy(n)
		case 'R':
			peer.WriteByte('R')
			peer.WriteByte(restartCount())
		}
	}
}
