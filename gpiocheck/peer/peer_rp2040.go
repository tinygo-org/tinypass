//go:build tinygo && rp2040

// Peer firmware for gpiocheck on RP2040 (Raspberry Pi Pico).
// Drives edge outputs on GP3 and GP4, and watches a DUT response on GP6 using
// PWM slice 7 at CPUFrequency, scaling ticks to 16 MHz to match the protocol.
// Control channel is UART0 on GP0/GP1 at 115200 baud.
package main

import (
	"device/rp"
	"machine"
	"runtime/interrupt"

	"github.com/tinygo-org/tinypass/internal/peer"
)

const (
	out1Bit uint32 = 1 << 3 // GP3
	out2Bit uint32 = 1 << 4 // GP4
	respBit uint32 = 1 << 6 // GP6
)

func waitCPUTicks(ticks uint32) {
	prev := uint16(rp.PWM.CH7_CTR.Get())
	var elapsed uint32
	for elapsed < ticks {
		ctr := uint16(rp.PWM.CH7_CTR.Get())
		elapsed += uint32(uint16(ctr - prev))
		prev = ctr
	}
}

func mapMask(mask uint8) uint32 {
	var m uint32
	if mask&1 != 0 {
		m |= out1Bit
	}
	if mask&2 != 0 {
		m |= out2Bit
	}
	return m
}

func setOutputs(mask, level uint8) {
	m := mapMask(mask)
	hi := mapMask(level) & m
	lo := m &^ hi
	if hi != 0 {
		rp.SIO.GPIO_OUT_SET.Set(hi)
	}
	if lo != 0 {
		rp.SIO.GPIO_OUT_CLR.Set(lo)
	}
	peer.WriteByte('S')
}

func genPulses(mask uint8, count, highTicks, lowTicks, txEvery uint16) {
	bits := mapMask(mask)
	hiCPU := peer.ScaleFrom16MHz(highTicks)
	loCPU := peer.ScaleFrom16MHz(lowTicks)

	for rp.UART0.UARTFR.HasBits(rp.UART0_UARTFR_BUSY) {
	}

	irqState := interrupt.Disable()
	peer.StartCounter()
	rp.SIO.GPIO_OUT_CLR.Set(bits)

	var txCount uint16
	for i := uint16(0); i < count; i++ {
		rp.SIO.GPIO_OUT_SET.Set(bits)
		if hiCPU > 4 {
			waitCPUTicks(hiCPU)
		}
		rp.SIO.GPIO_OUT_CLR.Set(bits)

		if txEvery > 0 {
			txCount++
			if txCount == txEvery {
				txCount = 0
				for rp.UART0.UARTFR.HasBits(rp.UART0_UARTFR_TXFF) {
				}
				rp.UART0.UARTDR.Set('x')
			}
		}

		if loCPU > 4 {
			waitCPUTicks(loCPU)
		}
	}

	if txEvery > 0 {
		for rp.UART0.UARTFR.HasBits(rp.UART0_UARTFR_BUSY) {
		}
	}
	peer.StopCounter()
	interrupt.Restore(irqState)
	peer.WriteByte('G')
}

func measureLatency(timeoutMs uint16) {
	cpuHz := uint64(machine.CPUFrequency())
	limitTicks := uint64(timeoutMs) * (cpuHz / 1000)
	limitOvf := uint32(limitTicks >> 16)
	limitRem := uint16(limitTicks)

	rp.SIO.GPIO_OUT_CLR.Set(out1Bit)
	startUS := rp.TIMER.TIMERAWL.Get()
	for rp.SIO.GPIO_IN.Get()&respBit != 0 && rp.TIMER.TIMERAWL.Get()-startUS < 2000 {
	}

	irqState := interrupt.Disable()
	peer.StartCounter()
	rp.SIO.GPIO_OUT_SET.Set(out1Bit)

	var (
		ovf     uint32
		ticks   uint32
		matched uint8
	)
	for {
		if rp.SIO.GPIO_IN.Get()&respBit != 0 {
			ctr := uint16(rp.PWM.CH7_CTR.Get())
			capOvf := ovf
			if rp.PWM.INTR.Get()&peer.PWMSlice7Mask != 0 {
				rp.PWM.INTR.Set(peer.PWMSlice7Mask)
				ovf++
				if ctr < 0x8000 {
					capOvf = ovf
				}
			}
			ticks = capOvf<<16 | uint32(ctr)
			matched = 1
			break
		}
		if rp.PWM.INTR.Get()&peer.PWMSlice7Mask != 0 {
			rp.PWM.INTR.Set(peer.PWMSlice7Mask)
			ovf++
		}
		if ovf >= limitOvf && (ovf > limitOvf || uint16(rp.PWM.CH7_CTR.Get()) >= limitRem) {
			break
		}
	}

	rp.SIO.GPIO_OUT_CLR.Set(out1Bit)
	peer.StopCounter()
	interrupt.Restore(irqState)

	peer.WriteByte('L')
	peer.WriteU32(peer.ScaleTo16MHz(ticks))
	peer.WriteByte(matched)
}

// armFall clears the falling edge latch of GP6, RP2040 datasheet section 2.19.3.
func armFall() {
	rp.IO_BANK0.INTR0.Set(rp.IO_BANK0_INTR0_GPIO6_EDGE_LOW)
	peer.WriteByte('A')
}

func readFall() {
	var fell, high uint8
	if rp.IO_BANK0.INTR0.HasBits(rp.IO_BANK0_INTR0_GPIO6_EDGE_LOW) {
		fell = 1
	}
	if rp.SIO.GPIO_IN.Get()&respBit != 0 {
		high = 1
	}
	peer.WriteByte('Q')
	peer.WriteByte(fell)
	peer.WriteByte(high)
}

func main() {
	machine.GP3.Configure(machine.PinConfig{Mode: machine.PinOutput})
	machine.GP4.Configure(machine.PinConfig{Mode: machine.PinOutput})
	machine.GP3.Low()
	machine.GP4.Low()
	machine.GP6.Configure(machine.PinConfig{Mode: machine.PinInput})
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
