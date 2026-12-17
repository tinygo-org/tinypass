//go:build tinygo && avr

// ATmega328P (Arduino Uno R3 or Nano R3) peer. TWI target on A4/A5, D7 as an
// open-drain fault pin wired to SDA, control UART on D0/D1.
package main

import (
	"device/avr"
	"runtime/interrupt"
	"time"
)

const (
	idleSpins = 40000

	// TWI control bits (ATmega328P datasheet section 22.9).
	twcrTWINT = 1 << 7
	twcrTWEA  = 1 << 6
	twcrTWSTO = 1 << 4
	twcrTWEN  = 1 << 2

	// D7 is PD7, used as an open-drain fault injector on SDA.
	pinFault = 1 << 7

	// A4 (PC4) is SDA and A5 (PC5) is SCL.
	pinSDA = 1 << 4
	pinSCL = 1 << 5
)

var stretchNow bool

func peerInit() {
	setFaultLow(false)
}

// Status 0xA0 covers both STOP and repeated START (ATmega328P datasheet
// section 22.7.4), so the count is unknown.
func restartCount() byte {
	return 0xFF
}

func enablePeer() {
	resetState()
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
		if gotByte(avr.TWDR.Get()) {
			avr.TWCR.Set(twcrTWINT)
			return false, true
		}
		avr.TWCR.Set(twcrTWINT | twcrTWEA | twcrTWEN)
		return false, false

	case 0x88, 0xA0:
		// Data NACKed or STOP/repeated START received.
		avr.TWCR.Set(twcrTWINT | twcrTWEA | twcrTWEN)
		return false, true

	case 0xA8, 0xB0:
		// SLA+R received, ACK returned. TWI stretches SCL until TWINT is cleared.
		if stretchTicks > 0 {
			stretchNow = true
			return false, true
		}
		lastTxCount = 0
		lastTxNack = 0
		avr.TWDR.Set(nextReadByte())
		avr.TWCR.Set(twcrTWINT | twcrTWEA | twcrTWEN)
		return false, false

	case 0xB8:
		// Data transmitted, ACK received.
		if holdNextRead {
			holdNextRead = false
			return true, true
		}
		avr.TWDR.Set(nextReadByte())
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

func servicePeer() {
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
	if stretchNow {
		stretchNow = false
		time.Sleep(time.Duration(stretchTicks) * 10 * time.Millisecond)
		stretchTicks = 0
		lastTxCount = 0
		lastTxNack = 0
		avr.TWDR.Set(nextReadByte())
		avr.TWCR.Set(twcrTWINT | twcrTWEA | twcrTWEN)
	}
}

// holdBusBusy acts as another controller that owns the bus. It sends a START,
// holds SCL low for ms milliseconds, then sends a STOP.
func holdBusBusy(ms uint8) {
	avr.TWCR.Set(0)
	avr.DDRC.ClearBits(pinSDA | pinSCL)
	avr.PORTC.SetBits(pinSDA | pinSCL)
	busyWait(20 * time.Microsecond)
	busDrive(pinSDA)
	busyWait(20 * time.Microsecond)
	busDrive(pinSCL)
	time.Sleep(time.Duration(ms) * time.Millisecond)
	busRelease(pinSCL)
	busyWait(20 * time.Microsecond)
	busRelease(pinSDA)
	busyWait(20 * time.Microsecond)
	enablePeer()
}

// busDrive pulls a line low. busRelease lets it float up with the internal
// pull-up, which TWI also uses (ATmega328P datasheet section 22.5.1).
func busDrive(bit uint8) {
	avr.PORTC.ClearBits(bit)
	avr.DDRC.SetBits(bit)
}

func busRelease(bit uint8) {
	avr.DDRC.ClearBits(bit)
	avr.PORTC.SetBits(bit)
}

func setFaultLow(hold bool) {
	avr.PORTD.ClearBits(pinFault)
	if hold {
		avr.TWCR.Set(twcrTWINT)
		avr.DDRD.SetBits(pinFault)
	} else {
		avr.DDRD.ClearBits(pinFault)
		enablePeer()
	}
}
