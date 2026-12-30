//go:build tinygo && avr

// Peer firmware for gpiocheck on ATmega328P (Arduino Uno R3 or Nano R3).
// Drives edge outputs on D7 (PD7) and D6 (PD6), and watches a DUT response on
// D2 (PD2). Control channel is UART on D0/D1 at 115200 baud.
//
// Commands, all multi-byte values little endian, 16 MHz ticks (62.5 ns/tick):
//
//	'P'                                       reply 'K'
//	'S' mask8 level8                          set output level, reply 'S'
//	'G' mask8 count16 hi16 lo16 txEvery16     drive pulses, reply 'G'
//	'L' timeoutMs16                           measure latency, reply 6 bytes
//	'A'                                       arm the falling edge latch, reply 'A'
//	'Q'                                       read the latch and level, reply 3 bytes
package main

import (
	"device/avr"
	"runtime/interrupt"

	"github.com/tinygo-org/tinypass/internal/peer"
)

const (
	out1Mask uint8 = 1 << 7 // D7 (PD7)
	out2Mask uint8 = 1 << 6 // D6 (PD6)
	respMask uint8 = 1 << 2 // D2 (PD2)

	tccr1bCS10 = 1 << 0
	tifr1TOV1  = 1 << 0
	ucsr0aUDRE = 1 << 5
)

func startTimer1() {
	avr.TCCR1A.Set(0)
	avr.TCCR1B.Set(0)
	avr.TCNT1H.Set(0)
	avr.TCNT1L.Set(0)
	avr.TIFR1.Set(tifr1TOV1)
	avr.TCCR1B.Set(tccr1bCS10)
}

func waitTicks(ticks uint16) {
	start := peer.ReadTCNT1()
	for peer.ReadTCNT1()-start < ticks {
	}
}

func mapMask(mask uint8) uint8 {
	var m uint8
	if mask&1 != 0 {
		m |= out1Mask
	}
	if mask&2 != 0 {
		m |= out2Mask
	}
	return m
}

func setOutputs(mask, level uint8) {
	m := mapMask(mask)
	v := mapMask(level)
	cur := avr.PORTD.Get()
	avr.PORTD.Set((cur &^ m) | (v & m))
	peer.WriteByte('S')
}

func genPulses(mask uint8, count, highTicks, lowTicks, txEvery uint16) {
	portMask := mapMask(mask)
	for !avr.UCSR0A.HasBits(ucsr0aUDRE) {
	}

	irqState := interrupt.Disable()
	startTimer1()

	base := avr.PORTD.Get() &^ portMask
	hi := base | portMask
	lo := base
	avr.PORTD.Set(lo)

	var txCount uint16
	for i := uint16(0); i < count; i++ {
		switch {
		case highTicks <= 2:
			avr.PORTD.Set(hi)
			avr.PORTD.Set(lo)
		case highTicks <= 4:
			avr.PORTD.Set(hi)
			avr.Asm("nop")
			avr.Asm("nop")
			avr.PORTD.Set(lo)
		case highTicks <= 8:
			avr.PORTD.Set(hi)
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.PORTD.Set(lo)
		case highTicks <= 16:
			avr.PORTD.Set(hi)
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.Asm("nop")
			avr.PORTD.Set(lo)
		default:
			avr.PORTD.Set(hi)
			waitTicks(highTicks - 12)
			avr.PORTD.Set(lo)
		}

		if txEvery > 0 {
			txCount++
			if txCount == txEvery {
				txCount = 0
				for !avr.UCSR0A.HasBits(ucsr0aUDRE) {
				}
				avr.UDR0.Set('x')
			}
		}

		if lowTicks > 16 {
			waitTicks(lowTicks - 12)
		} else if lowTicks > 0 {
			waitTicks(lowTicks)
		}
	}

	if txEvery > 0 {
		for !avr.UCSR0A.HasBits(ucsr0aUDRE) {
		}
	}
	peer.StopTimer1()
	interrupt.Restore(irqState)
	peer.WriteByte('G')
}

func measureLatency(timeoutMs uint16) {
	limitTicks := uint32(timeoutMs) * 16000
	limitOvf := uint16(limitTicks >> 16)
	limitRem := uint16(limitTicks)

	avr.PORTD.ClearBits(out1Mask)
	for i := 0; i < 4000 && avr.PIND.Get()&respMask != 0; i++ {
	}

	irqState := interrupt.Disable()
	startTimer1()
	avr.PORTD.SetBits(out1Mask)

	var (
		ovf     uint16
		ticks   uint32
		matched uint8
	)
	for {
		if avr.PIND.Get()&respMask != 0 {
			tcnt := peer.ReadTCNT1()
			capOvf := ovf
			if avr.TIFR1.Get()&tifr1TOV1 != 0 {
				avr.TIFR1.Set(tifr1TOV1)
				ovf++
				if tcnt < 0x8000 {
					capOvf = ovf
				}
			}
			ticks = uint32(capOvf)<<16 | uint32(tcnt)
			matched = 1
			break
		}
		if avr.TIFR1.Get()&tifr1TOV1 != 0 {
			avr.TIFR1.Set(tifr1TOV1)
			ovf++
		}
		if ovf >= limitOvf && (ovf > limitOvf || peer.ReadTCNT1() >= limitRem) {
			break
		}
	}

	avr.PORTD.ClearBits(out1Mask)
	peer.StopTimer1()
	interrupt.Restore(irqState)

	peer.WriteByte('L')
	peer.WriteU32(ticks)
	peer.WriteByte(matched)
}

// armFall clears the INT0 flag. The flag latches a falling edge on D2 with the
// interrupt disabled, ATmega328P datasheet section 13.2.
func armFall() {
	avr.EIFR.Set(avr.EIFR_INTF0)
	peer.WriteByte('A')
}

func readFall() {
	var fell, high uint8
	if avr.EIFR.HasBits(avr.EIFR_INTF0) {
		fell = 1
	}
	if avr.PIND.HasBits(respMask) {
		high = 1
	}
	peer.WriteByte('Q')
	peer.WriteByte(fell)
	peer.WriteByte(high)
}

func main() {
	// D7 and D6 as outputs driven low, D2 as input.
	avr.PORTD.ClearBits(out1Mask | out2Mask)
	avr.DDRD.SetBits(out1Mask | out2Mask)
	avr.DDRD.ClearBits(respMask)
	avr.EICRA.Set(avr.EICRA_ISC01)
	peer.Configure()

	for {
		f, ok := peer.Poll()
		if !ok {
			continue
		}
		switch f.Cmd {
		case 'P':
			peer.WriteByte('K')
		case 'S':
			mask, ok := f.Byte()
			if !ok {
				break
			}
			level, ok := f.Byte()
			if !ok {
				break
			}
			setOutputs(mask, level)
		case 'G':
			mask, ok := f.Byte()
			if !ok {
				break
			}
			count, ok := f.U16()
			if !ok {
				break
			}
			hi, ok := f.U16()
			if !ok {
				break
			}
			lo, ok := f.U16()
			if !ok {
				break
			}
			txEvery, ok := f.U16()
			if !ok {
				break
			}
			genPulses(mask, count, hi, lo, txEvery)
		case 'L':
			tout, ok := f.U16()
			if !ok {
				break
			}
			measureLatency(tout)
		case 'A':
			armFall()
		case 'Q':
			readFall()
		}
	}
}
