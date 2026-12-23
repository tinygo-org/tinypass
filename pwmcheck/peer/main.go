//go:build tinygo && avr

// Peer firmware for pwmcheck on ATmega328P (Arduino Uno R3 or Nano R3).
// Measures PWM signals on D8 (PB0, Timer1 ICP1) and watches a marker pin on
// D2 (PD2). Control channel is UART on D0/D1 at 115200 baud.
//
// Commands, all multi-byte values little endian:
//
//	'P'                        reply 'K'
//	'M' windowMs16             measure PWM for windowMs, reply 22 bytes
//	'L' targetHigh32 toutMs16  measure Set latency after D2 rises, reply 8 bytes
package main

import (
	"device/avr"
	"runtime/interrupt"

	"github.com/tinygo-org/tinypass/internal/peer"
)

const (
	// Timer1 bit masks (ATmega328P datasheet section 16.11).
	tccr1bCS10  = 1 << 0
	tccr1bICES1 = 1 << 6
	tifr1TOV1   = 1 << 0
	tifr1ICF1   = 1 << 5
)

func startTimer1(rising bool) {
	avr.TCCR1A.Set(0)
	avr.TCCR1B.Set(0)
	avr.TCNT1H.Set(0)
	avr.TCNT1L.Set(0)
	avr.TIFR1.Set(tifr1TOV1 | tifr1ICF1)
	b := uint8(tccr1bCS10)
	if rising {
		b |= tccr1bICES1
	}
	avr.TCCR1B.Set(b)
}

// captureHighPulse arms the falling edge right after reading ICR1 so 100 kHz
// pulses (80 cycles) are caught (ATmega328P datasheet section 16.6.3).
func captureHighPulse() uint32 {
	startTimer1(true)
	var ovf uint16
	for {
		flags := avr.TIFR1.Get()
		if flags&tifr1ICF1 != 0 {
			rLo := avr.ICR1L.Get()
			rHi := avr.ICR1H.Get()
			avr.TCCR1B.Set(tccr1bCS10)
			avr.TIFR1.Set(tifr1ICF1)
			rIcr := uint16(rLo) | uint16(rHi)<<8
			rOvf := ovf
			if flags&tifr1TOV1 != 0 {
				avr.TIFR1.Set(tifr1TOV1)
				ovf++
				if rIcr < 0x8000 {
					rOvf = ovf
				}
			}
			riseTS := uint32(rOvf)<<16 | uint32(rIcr)

			for {
				f2 := avr.TIFR1.Get()
				if f2&tifr1ICF1 != 0 {
					fIcr := peer.ReadICR1()
					fOvf := ovf
					if f2&tifr1TOV1 != 0 {
						avr.TIFR1.Set(tifr1TOV1)
						ovf++
						if fIcr < 0x8000 {
							fOvf = ovf
						}
					}
					fallTS := uint32(fOvf)<<16 | uint32(fIcr)
					return fallTS - riseTS
				}
				if f2&tifr1TOV1 != 0 {
					avr.TIFR1.Set(tifr1TOV1)
					ovf++
					if ovf > 12 {
						return 0
					}
				}
			}
		}
		if flags&tifr1TOV1 != 0 {
			avr.TIFR1.Set(tifr1TOV1)
			ovf++
			if ovf > 12 {
				return 0
			}
		}
	}
}

func measureWindow(windowMs uint16) {
	// Window in 16 MHz ticks (16000 ticks per ms), split into 16-bit overflow
	// count and remainder so TCNT1 is only polled once ovf reaches limitOvf.
	limitTicks := uint32(windowMs) * 16000
	limitOvf := uint16(limitTicks >> 16)
	limitRem := uint16(limitTicks)

	mask := interrupt.Disable()

	// Arm for the opposite of the initial pin state so a single edge is caught,
	// then stay on rising edges so ICES1 does not toggle every half-period.
	rising := avr.PINB.Get()&1 == 0
	startTimer1(rising)

	var (
		ovf        uint16
		edges      uint32
		haveRise   bool
		lastRise   uint32
		period     uint32
		high       uint32
		minPeriod  uint32 = 0xFFFFFFFF
		maxPeriod  uint32
		havePeriod bool
	)

	for {
		flags := avr.TIFR1.Get()
		if flags&tifr1ICF1 != 0 {
			icr := peer.ReadICR1()
			avr.TIFR1.Set(tifr1ICF1)

			capOvf := ovf
			if flags&tifr1TOV1 != 0 {
				avr.TIFR1.Set(tifr1TOV1)
				ovf++
				if icr < 0x8000 {
					capOvf = ovf
				}
			}

			edges++
			if !rising {
				rising = true
				avr.TCCR1B.Set(tccr1bCS10 | tccr1bICES1)
				avr.TIFR1.Set(tifr1ICF1)
			} else {
				ts := uint32(capOvf)<<16 | uint32(icr)
				if haveRise {
					p := ts - lastRise
					period = p
					havePeriod = true
					if p < minPeriod {
						minPeriod = p
					}
					if p > maxPeriod {
						maxPeriod = p
					}
				}
				lastRise = ts
				haveRise = true
			}
			if ovf > limitOvf {
				break
			}
		} else {
			if flags&tifr1TOV1 != 0 {
				avr.TIFR1.Set(tifr1TOV1)
				ovf++
			}
			if ovf >= limitOvf && (ovf > limitOvf || peer.ReadTCNT1() >= limitRem) {
				break
			}
		}
	}

	level := avr.PINB.Get() & 1
	if havePeriod {
		high = captureHighPulse()
	}
	peer.StopTimer1()
	interrupt.Restore(mask)

	if !havePeriod {
		minPeriod = 0
	}
	peer.WriteByte('M')
	peer.WriteU32(edges)
	peer.WriteU32(period)
	peer.WriteU32(high)
	peer.WriteU32(minPeriod)
	peer.WriteU32(maxPeriod)
	peer.WriteByte(level)
}

func measureLatency(targetHigh uint32, timeoutMs uint16) {
	limitTicks := uint32(timeoutMs) * 16000
	limitOvf := uint16(limitTicks >> 16)
	limitRem := uint16(limitTicks)

	tol := targetHigh / 10
	if tol < 32 {
		tol = 32
	}

	mask := interrupt.Disable()
	rising := true
	startTimer1(rising)

	var (
		ovf      uint16
		haveRise bool
		lastRise uint32
		marked   bool
		periods  uint16
		gotHigh  uint32
		matched  uint8
	)

	for {
		if !marked && avr.PIND.Get()&(1<<2) != 0 {
			marked = true
			periods = 0
		}

		flags := avr.TIFR1.Get()
		if flags&tifr1ICF1 != 0 {
			icr := peer.ReadICR1()
			wasRising := rising
			rising = !rising
			if rising {
				avr.TCCR1B.Set(tccr1bCS10 | tccr1bICES1)
			} else {
				avr.TCCR1B.Set(tccr1bCS10)
			}
			avr.TIFR1.Set(tifr1ICF1)

			capOvf := ovf
			if flags&tifr1TOV1 != 0 {
				avr.TIFR1.Set(tifr1TOV1)
				ovf++
				if icr < 0x8000 {
					capOvf = ovf
				}
			}

			ts := uint32(capOvf)<<16 | uint32(icr)
			if wasRising {
				if marked {
					periods++
				}
				lastRise = ts
				haveRise = true
			} else if haveRise {
				h := ts - lastRise
				if marked {
					gotHigh = h
					var diff uint32
					if h > targetHigh {
						diff = h - targetHigh
					} else {
						diff = targetHigh - h
					}
					if diff <= tol {
						matched = 1
						break
					}
				}
			}
		} else if flags&tifr1TOV1 != 0 {
			avr.TIFR1.Set(tifr1TOV1)
			ovf++
		}

		if ovf >= limitOvf {
			if ovf > limitOvf || peer.ReadTCNT1() >= limitRem {
				break
			}
		}
	}

	peer.StopTimer1()
	interrupt.Restore(mask)
	peer.WriteByte('L')
	peer.WriteU16(periods)
	peer.WriteU32(gotHigh)
	peer.WriteByte(matched)
}

func main() {
	// D8 (PB0, ICP1) and D2 (PD2, marker) as inputs.
	avr.DDRB.ClearBits(1 << 0)
	avr.DDRD.ClearBits(1 << 2)
	peer.Configure()

	for {
		cmd, err := peer.UART.ReadByte()
		if err != nil {
			continue
		}
		switch cmd {
		case 'P':
			peer.WriteByte('K')
		case 'M':
			win, ok := peer.ReadU16()
			if !ok {
				break
			}
			measureWindow(win)
		case 'L':
			target, ok := peer.ReadU32()
			if !ok {
				break
			}
			tout, ok := peer.ReadU16()
			if !ok {
				break
			}
			measureLatency(target, tout)
		}
	}
}
