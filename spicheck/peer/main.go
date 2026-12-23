//go:build tinygo && avr

// Peer firmware for spicheck on ATmega328P (Arduino Uno R3 or Nano R3).
// Runs hardware SPI in target mode on D10..D13 (SS/MOSI/MISO/SCK). Control
// channel is UART on D0/D1 at 115200 baud.
//
// Commands, all multi-byte values little endian:
//
//	'P'                                    reply 'K'
//	'X' mode8 lsb8 count16 rxSeed8 txSeed8 reply 'K', run target transfer,
//	                                       reply 'X' got16 wrong16
//	'R' count16                            reply 'K', measure 8 SCK rising
//	                                       edges while SS is low, reply 'R'
//	                                       edges32 ticks32
package main

import (
	"device/avr"
	"runtime/interrupt"

	"github.com/tinygo-org/tinypass/internal/peer"
)

const (
	maxBuf = 64

	// SPI register bits (ATmega328P datasheet section 19.5).
	spcrSPE  = 1 << 6
	spcrDORD = 1 << 5
	spcrCPOL = 1 << 3
	spcrCPHA = 1 << 2
	spsrSPIF = 1 << 7

	// Port B pins: PB2=SS(D10), PB3=MOSI(D11), PB4=MISO(D12), PB5=SCK(D13).
	pinSS   = 1 << 2
	pinMOSI = 1 << 3
	pinMISO = 1 << 4
	pinSCK  = 1 << 5

	tccr1bCS10 = 1 << 0
	tccr1bCS11 = 1 << 1
	tifr1TOV1  = 1 << 0
)

var (
	txBuf [maxBuf + 1]byte
	rxBuf [maxBuf]byte
)

func pattern(i uint16, seed byte) byte {
	return byte(i*167+(i>>8)*13) + seed
}

func runTargetTransfer(mode, lsb uint8, count uint16, rxSeed, txSeed byte) {
	if count > maxBuf {
		count = maxBuf
	}
	for i := uint16(0); i < count; i++ {
		txBuf[i] = pattern(i, txSeed)
	}
	txBuf[count] = 0

	avr.SPCR.Set(0)
	avr.DDRB.SetBits(pinMISO)
	avr.DDRB.ClearBits(pinSS | pinMOSI | pinSCK)
	avr.PORTB.SetBits(pinSS)

	spcr := uint8(spcrSPE)
	if lsb != 0 {
		spcr |= spcrDORD
	}
	if mode&2 != 0 {
		spcr |= spcrCPOL
	}
	if mode&1 != 0 {
		spcr |= spcrCPHA
	}

	_ = avr.SPSR.Get()
	_ = avr.SPDR.Get()
	avr.SPCR.Set(spcr)
	avr.SPDR.Set(txBuf[0])

	peer.WriteByte('K')

	var waited uint32
	for avr.PINB.Get()&pinSS != 0 {
		waited++
		if waited > 500000 {
			avr.SPCR.Set(0)
			peer.WriteByte('X')
			peer.WriteU16(0)
			peer.WriteU16(0)
			return
		}
	}

	avr.TCCR1A.Set(0)
	avr.TCCR1B.Set(0)
	avr.TCNT1H.Set(0)
	avr.TCNT1L.Set(0)
	avr.TIFR1.Set(tifr1TOV1)
	avr.TCCR1B.Set(tccr1bCS11 | tccr1bCS10)

	// Keep the SPIF loop free of pattern math and interrupts so SPDR reloads in a few cycles.
	mask := interrupt.Disable()
	var (
		got uint16
		ovf uint8
	)
	for got < count {
		if avr.SPSR.Get()&spsrSPIF != 0 {
			rxBuf[got] = avr.SPDR.Get()
			got++
			avr.SPDR.Set(txBuf[got])
			continue
		}
		if avr.PINB.Get()&pinSS != 0 {
			break
		}
		if avr.TIFR1.Get()&tifr1TOV1 != 0 {
			avr.TIFR1.Set(tifr1TOV1)
			ovf++
			if ovf >= 2 {
				break
			}
		}
	}
	avr.TCCR1B.Set(0)
	interrupt.Restore(mask)

	waited = 0
	for avr.PINB.Get()&pinSS == 0 {
		waited++
		if waited > 500000 {
			break
		}
	}
	avr.SPCR.Set(0)

	var wrong uint16
	for i := uint16(0); i < got; i++ {
		if rxBuf[i] != pattern(i, rxSeed) {
			wrong++
		}
	}

	peer.WriteByte('X')
	peer.WriteU16(got)
	peer.WriteU16(wrong)
}

func measureSCK() {
	avr.SPCR.Set(0)
	avr.DDRB.ClearBits(pinSS | pinMOSI | pinMISO | pinSCK)
	avr.PORTB.SetBits(pinSS)

	avr.TCCR1A.Set(0)
	avr.TCCR1B.Set(0)
	avr.TCNT1H.Set(0)
	avr.TCNT1L.Set(0)
	avr.TIFR1.Set(tifr1TOV1)

	peer.WriteByte('K')

	var waited uint32
	for avr.PINB.Get()&pinSS != 0 {
		waited++
		if waited > 500000 {
			peer.WriteByte('R')
			peer.WriteU32(0)
			peer.WriteU32(0)
			return
		}
	}

	mask := interrupt.Disable()
	avr.TCCR1B.Set(tccr1bCS10)
	var (
		ovf      uint16
		edges    uint8
		firstOvf uint16
		firstT   uint16
		lastOvf  uint16
		lastT    uint16
	)

	// Timestamp only the first and eighth rising edges of the first byte so
	// per-edge loop work stays below half a 100 kHz SCK period (80 cycles).
	for avr.PINB.Get()&pinSCK != 0 {
		if avr.PINB.Get()&pinSS != 0 {
			goto done
		}
		if avr.TIFR1.Get()&tifr1TOV1 != 0 {
			avr.TIFR1.Set(tifr1TOV1)
			ovf++
			if ovf > 200 {
				goto done
			}
		}
	}
	for avr.PINB.Get()&pinSCK == 0 {
		if avr.PINB.Get()&pinSS != 0 {
			goto done
		}
		if avr.TIFR1.Get()&tifr1TOV1 != 0 {
			avr.TIFR1.Set(tifr1TOV1)
			ovf++
			if ovf > 200 {
				goto done
			}
		}
	}
	firstT = peer.ReadTCNT1()
	firstOvf = ovf
	if avr.TIFR1.Get()&tifr1TOV1 != 0 {
		avr.TIFR1.Set(tifr1TOV1)
		ovf++
		if firstT < 0x8000 {
			firstOvf = ovf
		}
	}
	edges = 1

	for edges < 8 {
		for avr.PINB.Get()&pinSCK != 0 {
			if avr.PINB.Get()&pinSS != 0 {
				goto done
			}
			if avr.TIFR1.Get()&tifr1TOV1 != 0 {
				avr.TIFR1.Set(tifr1TOV1)
				ovf++
				if ovf > 200 {
					goto done
				}
			}
		}
		for avr.PINB.Get()&pinSCK == 0 {
			if avr.PINB.Get()&pinSS != 0 {
				goto done
			}
			if avr.TIFR1.Get()&tifr1TOV1 != 0 {
				avr.TIFR1.Set(tifr1TOV1)
				ovf++
				if ovf > 200 {
					goto done
				}
			}
		}
		edges++
	}
	lastT = peer.ReadTCNT1()
	lastOvf = ovf
	if avr.TIFR1.Get()&tifr1TOV1 != 0 {
		avr.TIFR1.Set(tifr1TOV1)
		ovf++
		if lastT < 0x8000 {
			lastOvf = ovf
		}
	}

done:
	avr.TCCR1B.Set(0)
	interrupt.Restore(mask)

	waited = 0
	for avr.PINB.Get()&pinSS == 0 {
		waited++
		if waited > 500000 {
			break
		}
	}

	var ticks uint32
	if edges == 8 {
		firstTS := uint32(firstOvf)<<16 | uint32(firstT)
		lastTS := uint32(lastOvf)<<16 | uint32(lastT)
		ticks = lastTS - firstTS
	}
	peer.WriteByte('R')
	peer.WriteU32(uint32(edges))
	peer.WriteU32(ticks)
}

func main() {
	peer.Configure()

	for {
		cmd, err := peer.UART.ReadByte()
		if err != nil {
			continue
		}
		switch cmd {
		case 'P':
			peer.WriteByte('K')
		case 'X':
			mode, ok := peer.ReadByte()
			if !ok {
				break
			}
			lsb, ok := peer.ReadByte()
			if !ok {
				break
			}
			count, ok := peer.ReadU16()
			if !ok {
				break
			}
			rxSeed, ok := peer.ReadByte()
			if !ok {
				break
			}
			txSeed, ok := peer.ReadByte()
			if !ok {
				break
			}
			runTargetTransfer(mode, lsb, count, rxSeed, txSeed)
		case 'R':
			_, ok := peer.ReadU16()
			if !ok {
				break
			}
			measureSCK()
		}
	}
}
