//go:build tinygo && rp2040

// Peer firmware for spicheck on RP2040 (Raspberry Pi Pico).
// Runs an SPI target on GP16..GP19 (MISO/CS/SCK/MOSI) using single-cycle SIO
// GPIO registers so all four SPI modes work with continuous CS-low bursts
// (PL022 slave requires CS pulses between bytes when SPH=0, RP2040 datasheet
// section 4.4.3.9). Control channel is UART0 on GP0/GP1 at 115200 baud.
package main

import (
	"device/rp"
	"machine"
	"runtime/interrupt"
	_ "unsafe" // required for //go:section

	"github.com/tinygo-org/tinypass/internal/peer"
)

const (
	maxBuf = 64

	// Match Pico DUT pins straight across: GP16=MISO, GP17=CS, GP18=SCK, GP19=MOSI.
	pinMISO uint32 = 1 << 16
	pinCS   uint32 = 1 << 17
	pinSCK  uint32 = 1 << 18
	pinMOSI uint32 = 1 << 19
)

var (
	txBuf [maxBuf + 1]byte
	rxBuf [maxBuf]byte
)

func pattern(i uint16, seed byte) byte {
	return byte(i*167+(i>>8)*13) + seed
}

func configureSPIPins() {
	machine.GP16.Configure(machine.PinConfig{Mode: machine.PinInput})
	machine.GP17.Configure(machine.PinConfig{Mode: machine.PinInputPullup})
	machine.GP18.Configure(machine.PinConfig{Mode: machine.PinInput})
	machine.GP19.Configure(machine.PinConfig{Mode: machine.PinInput})
}

func runTargetTransfer(mode, lsb uint8, count uint16, rxSeed, txSeed byte) {
	if count > maxBuf {
		count = maxBuf
	}
	for i := uint16(0); i < count; i++ {
		txBuf[i] = pattern(i, txSeed)
	}
	txBuf[count] = 0

	configureSPIPins()
	rp.SIO.GPIO_OE_CLR.Set(pinMISO)

	cpol := (mode >> 1) & 1
	cpha := mode & 1
	var sampleVal uint32
	if cpol == cpha {
		sampleVal = pinSCK
	}
	shiftVal := pinSCK ^ sampleVal

	peer.WriteByte('K')

	// Wait up to 500 ms for CS low.
	startUS := rp.TIMER.TIMERAWL.Get()
	for rp.SIO.GPIO_IN.Get()&pinCS != 0 {
		if rp.TIMER.TIMERAWL.Get()-startUS > 500_000 {
			peer.WriteByte('X')
			peer.WriteU16(0)
			peer.WriteU16(0)
			return
		}
	}

	mask := interrupt.Disable()
	rp.SIO.GPIO_OE_SET.Set(pinMISO)
	xferStartUS := rp.TIMER.TIMERAWL.Get()

	got := transferBits(count, lsb, cpha, sampleVal, shiftVal, xferStartUS)

	rp.SIO.GPIO_OE_CLR.Set(pinMISO)
	interrupt.Restore(mask)

	endUS := rp.TIMER.TIMERAWL.Get()
	for rp.SIO.GPIO_IN.Get()&pinCS == 0 {
		if rp.TIMER.TIMERAWL.Get()-endUS > 500_000 {
			break
		}
	}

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
	configureSPIPins()
	peer.WriteByte('K')

	startUS := rp.TIMER.TIMERAWL.Get()
	for rp.SIO.GPIO_IN.Get()&pinCS != 0 {
		if rp.TIMER.TIMERAWL.Get()-startUS > 500_000 {
			peer.WriteByte('R')
			peer.WriteU32(0)
			peer.WriteU32(0)
			return
		}
	}

	mask := interrupt.Disable()
	peer.StartCounter()
	var (
		ovf      uint32
		edges    uint8
		firstOvf uint32
		firstT   uint16
		lastOvf  uint32
		lastT    uint16
	)

	// Measure the 8 rising edges of the first byte at CPUFrequency, then scale
	// to 16 MHz ticks to match the peer protocol.
	for rp.SIO.GPIO_IN.Get()&pinSCK != 0 {
		if rp.SIO.GPIO_IN.Get()&pinCS != 0 {
			goto done
		}
		if rp.PWM.INTR.Get()&peer.PWMSlice7Mask != 0 {
			rp.PWM.INTR.Set(peer.PWMSlice7Mask)
			ovf++
			if ovf > 1000 {
				goto done
			}
		}
	}
	for rp.SIO.GPIO_IN.Get()&pinSCK == 0 {
		if rp.SIO.GPIO_IN.Get()&pinCS != 0 {
			goto done
		}
		if rp.PWM.INTR.Get()&peer.PWMSlice7Mask != 0 {
			rp.PWM.INTR.Set(peer.PWMSlice7Mask)
			ovf++
			if ovf > 1000 {
				goto done
			}
		}
	}
	firstT = uint16(rp.PWM.CH7_CTR.Get())
	firstOvf = ovf
	if rp.PWM.INTR.Get()&peer.PWMSlice7Mask != 0 {
		rp.PWM.INTR.Set(peer.PWMSlice7Mask)
		ovf++
		if firstT < 0x8000 {
			firstOvf = ovf
		}
	}
	edges = 1

	for edges < 8 {
		for rp.SIO.GPIO_IN.Get()&pinSCK != 0 {
			if rp.SIO.GPIO_IN.Get()&pinCS != 0 {
				goto done
			}
			if rp.PWM.INTR.Get()&peer.PWMSlice7Mask != 0 {
				rp.PWM.INTR.Set(peer.PWMSlice7Mask)
				ovf++
				if ovf > 1000 {
					goto done
				}
			}
		}
		for rp.SIO.GPIO_IN.Get()&pinSCK == 0 {
			if rp.SIO.GPIO_IN.Get()&pinCS != 0 {
				goto done
			}
			if rp.PWM.INTR.Get()&peer.PWMSlice7Mask != 0 {
				rp.PWM.INTR.Set(peer.PWMSlice7Mask)
				ovf++
				if ovf > 1000 {
					goto done
				}
			}
		}
		edges++
	}
	lastT = uint16(rp.PWM.CH7_CTR.Get())
	lastOvf = ovf
	if rp.PWM.INTR.Get()&peer.PWMSlice7Mask != 0 {
		rp.PWM.INTR.Set(peer.PWMSlice7Mask)
		ovf++
		if lastT < 0x8000 {
			lastOvf = ovf
		}
	}

done:
	peer.StopCounter()
	interrupt.Restore(mask)

	endUS := rp.TIMER.TIMERAWL.Get()
	for rp.SIO.GPIO_IN.Get()&pinCS == 0 {
		if rp.TIMER.TIMERAWL.Get()-endUS > 500_000 {
			break
		}
	}

	var ticks16 uint32
	if edges == 8 {
		firstTS := firstOvf<<16 | uint32(firstT)
		lastTS := lastOvf<<16 | uint32(lastT)
		ticksCPU := lastTS - firstTS
		cpuHz := uint64(machine.CPUFrequency())
		ticks16 = uint32((uint64(ticksCPU)*16_000_000 + cpuHz/2) / cpuHz)
	}
	peer.WriteByte('R')
	peer.WriteU32(uint32(edges))
	peer.WriteU32(ticks16)
}

func main() {
	configureSPIPins()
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

// transferBits runs from RAM. From flash the first transfer after boot waited on
// cold XIP cache lines and missed the first SCK edge at 250 kHz.
//
//go:section .ramfuncs
func transferBits(count uint16, lsb, cpha uint8, sampleVal, shiftVal, xferStartUS uint32) (got uint16) {
xferLoop:
	for got < count {
		tx := txBuf[got]
		var rx byte

		for bit := uint8(0); bit < 8; bit++ {
			var outBit byte
			if lsb != 0 {
				outBit = (tx >> bit) & 1
			} else {
				outBit = (tx >> (7 - bit)) & 1
			}

			if cpha == 0 {
				if outBit != 0 {
					rp.SIO.GPIO_OUT_SET.Set(pinMISO)
				} else {
					rp.SIO.GPIO_OUT_CLR.Set(pinMISO)
				}
				var in uint32
				for {
					in = rp.SIO.GPIO_IN.Get()
					if in&pinCS != 0 {
						break xferLoop
					}
					if in&pinSCK == sampleVal {
						break
					}
					if rp.TIMER.TIMERAWL.Get()-xferStartUS > 500_000 {
						break xferLoop
					}
				}
				inBit := byte(0)
				if in&pinMOSI != 0 {
					inBit = 1
				}
				if lsb != 0 {
					rx |= inBit << bit
				} else {
					rx = (rx << 1) | inBit
				}
				for {
					in = rp.SIO.GPIO_IN.Get()
					if in&pinCS != 0 {
						if bit == 7 {
							rxBuf[got] = rx
							got++
						}
						break xferLoop
					}
					if in&pinSCK == shiftVal {
						break
					}
					if rp.TIMER.TIMERAWL.Get()-xferStartUS > 500_000 {
						break xferLoop
					}
				}
			} else {
				for {
					in := rp.SIO.GPIO_IN.Get()
					if in&pinCS != 0 {
						break xferLoop
					}
					if in&pinSCK == shiftVal {
						break
					}
					if rp.TIMER.TIMERAWL.Get()-xferStartUS > 500_000 {
						break xferLoop
					}
				}
				if outBit != 0 {
					rp.SIO.GPIO_OUT_SET.Set(pinMISO)
				} else {
					rp.SIO.GPIO_OUT_CLR.Set(pinMISO)
				}
				var in uint32
				for {
					in = rp.SIO.GPIO_IN.Get()
					if in&pinCS != 0 {
						break xferLoop
					}
					if in&pinSCK == sampleVal {
						break
					}
					if rp.TIMER.TIMERAWL.Get()-xferStartUS > 500_000 {
						break xferLoop
					}
				}
				inBit := byte(0)
				if in&pinMOSI != 0 {
					inBit = 1
				}
				if lsb != 0 {
					rx |= inBit << bit
				} else {
					rx = (rx << 1) | inBit
				}
			}
		}

		rxBuf[got] = rx
		got++
	}
	return
}
