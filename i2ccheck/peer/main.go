//go:build tinygo && avr

// Peer firmware for i2ccheck on ATmega328P (Arduino Uno R3 or Nano R3).
// Runs hardware TWI in target mode at address 0x42 on A4/A5, with D7 as an
// open-drain stuck-bus fault pin wired to SDA. Control channel is UART on
// D0/D1 at 115200 baud.
//
// Commands:
//
//	'P'        reply 'K'
//	'S'        reply 'S', lastTxCount8, lastTxNack8, lastWriteCount8
//	'L' hold8  pull D7 low if hold!=0, release high-Z if 0; reply 'K'
//	'D' n8     drop off I2C bus after n data bytes of next write; reply 'K'
//	'E'        re-enable TWI target cleanly; reply 'K'
//	'H'        stretch and shift 0x00 on next read for DUT reset test; reply 'K'
//	'R'        reply 'R', 0xFF (repeated START count unknown)
package main

import (
	"device/avr"
	"machine"
	"runtime/interrupt"
	"time"
)

const (
	ctrlBaud  = 115200
	idleSpins = 40000
	twiAddr   = 0x42

	// TWI control bits (ATmega328P datasheet section 22.9).
	twcrTWINT = 1 << 7
	twcrTWEA  = 1 << 6
	twcrTWSTO = 1 << 4
	twcrTWEN  = 1 << 2

	// D7 is PD7, used as an open-drain fault injector on SDA.
	pinFault = 1 << 7
)

var (
	uart = machine.DefaultUART

	ram            [32]byte
	regPtr         uint8
	expectReg      bool
	wroteData      bool
	lastWriteCount uint8
	lastTxCount    uint8
	lastTxNack     uint8
	dropAfter      uint8
	holdNextRead   bool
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

func enableTWI() {
	dropAfter = 0
	holdNextRead = false
	avr.TWAR.Set(twiAddr << 1)
	avr.TWCR.Set(twcrTWINT | twcrTWEA | twcrTWEN)
}

func stepTWI() (doHold, done bool) {
	status := avr.TWSR.Get() & 0xF8
	switch status {
	case 0x60, 0x68:
		// SLA+W received, ACK returned.
		expectReg = true
		wroteData = false
		avr.TWCR.Set(twcrTWINT | twcrTWEA | twcrTWEN)
		return false, false

	case 0x80:
		// Data byte received, ACK returned.
		b := avr.TWDR.Get()
		if expectReg {
			regPtr = b
			expectReg = false
		} else {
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
				// Drop off the bus mid-transfer.
				dropAfter = 0
				avr.TWCR.Set(twcrTWINT)
				return false, true
			}
		}
		avr.TWCR.Set(twcrTWINT | twcrTWEA | twcrTWEN)
		return false, false

	case 0x88, 0xA0:
		// Data NACKed or STOP/repeated START received.
		avr.TWCR.Set(twcrTWINT | twcrTWEA | twcrTWEN)
		return false, true

	case 0xA8, 0xB0:
		// SLA+R received, ACK returned.
		lastTxCount = 0
		lastTxNack = 0
		avr.TWDR.Set(readReg(regPtr))
		regPtr++
		lastTxCount++
		avr.TWCR.Set(twcrTWINT | twcrTWEA | twcrTWEN)
		return false, false

	case 0xB8:
		// Data transmitted, ACK received.
		if holdNextRead {
			holdNextRead = false
			return true, true
		}
		avr.TWDR.Set(readReg(regPtr))
		regPtr++
		lastTxCount++
		avr.TWCR.Set(twcrTWINT | twcrTWEA | twcrTWEN)
		return false, false

	case 0xC0:
		// Data transmitted, NACK received.
		lastTxNack = 1
		avr.TWCR.Set(twcrTWINT | twcrTWEA | twcrTWEN)
		return false, true

	case 0xC8:
		// Last data transmitted, ACK received.
		avr.TWCR.Set(twcrTWINT | twcrTWEA | twcrTWEN)
		return false, true

	case 0x00:
		// Bus error.
		avr.TWCR.Set(twcrTWINT | twcrTWSTO | twcrTWEA | twcrTWEN)
		return false, true

	default:
		avr.TWCR.Set(twcrTWINT | twcrTWEA | twcrTWEN)
		return false, true
	}
}

func serviceTWI() {
	if avr.TWCR.Get()&twcrTWINT == 0 {
		return
	}
	// Poll TWINT with interrupts off until STOP or NACK so TWINT is cleared
	// before the next START arrives (ATmega328P datasheet section 22.7.3).
	mask := interrupt.Disable()
	for spins := uint16(0); spins < 20000; spins++ {
		if avr.TWCR.Get()&twcrTWINT == 0 {
			continue
		}
		spins = 0
		doHold, done := stepTWI()
		if doHold {
			interrupt.Restore(mask)
			// Stretch SCL past the DUT spin timeout so it hits CPUReset, then
			// shift 0x00 so TWI holds SDA low across reboot.
			time.Sleep(60 * time.Millisecond)
			avr.TWDR.Set(0x00)
			avr.TWCR.Set(twcrTWINT | twcrTWEA | twcrTWEN)
			return
		}
		if done {
			break
		}
	}
	interrupt.Restore(mask)
}

func readByte() (byte, bool) {
	for i := 0; i < idleSpins; i++ {
		serviceTWI()
		if b, err := uart.ReadByte(); err == nil {
			return b, true
		}
	}
	return 0, false
}

func setFaultLow(hold bool) {
	avr.PORTD.ClearBits(pinFault)
	if hold {
		avr.TWCR.Set(twcrTWINT)
		avr.DDRD.SetBits(pinFault)
	} else {
		avr.DDRD.ClearBits(pinFault)
		enableTWI()
	}
}

func main() {
	setFaultLow(false)
	uart.Configure(machine.UARTConfig{BaudRate: ctrlBaud})
	enableTWI()

	for {
		serviceTWI()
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
				enableTWI()
			} else {
				dropAfter = n
			}
			uart.WriteByte('K')
		case 'E':
			enableTWI()
			uart.WriteByte('K')
		case 'H':
			holdNextRead = true
			uart.WriteByte('K')
		case 'R':
			// Status 0xA0 covers both STOP and repeated START (ATmega328P
			// datasheet section 22.7.4), so the count is unknown.
			uart.WriteByte('R')
			uart.WriteByte(0xFF)
		}
	}
}
