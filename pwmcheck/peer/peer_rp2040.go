//go:build tinygo && rp2040

// Peer firmware for pwmcheck on RP2040 (Raspberry Pi Pico).
// Measures PWM signals on GP2 and watches a marker pin on GP6 using a free
// running PWM slice counter at CPUFrequency, scaling results to 16 MHz ticks
// to match the peer protocol. Control channel is UART0 on GP0/GP1 at 115200 baud.
package main

import (
	"device/rp"
	"machine"
	"runtime/interrupt"
)

const (
	ctrlBaud      = 115200
	readTimeoutUS = 200_000

	// Match Pico DUT pins straight across: GP2=PWM, GP6=marker.
	pinPWM        uint32 = 1 << 2
	pinMarker     uint32 = 1 << 6
	pwmSlice7Mask uint32 = 1 << 7
)

var uart = machine.DefaultUART

func readByte() (byte, bool) {
	startUS := rp.TIMER.TIMERAWL.Get()
	for rp.TIMER.TIMERAWL.Get()-startUS < readTimeoutUS {
		if b, err := uart.ReadByte(); err == nil {
			return b, true
		}
	}
	return 0, false
}

func readU16() (uint16, bool) {
	b0, ok := readByte()
	if !ok {
		return 0, false
	}
	b1, ok := readByte()
	if !ok {
		return 0, false
	}
	return uint16(b0) | uint16(b1)<<8, true
}

func readU32() (uint32, bool) {
	var v uint32
	for i := 0; i < 4; i++ {
		b, ok := readByte()
		if !ok {
			return 0, false
		}
		v |= uint32(b) << (8 * i)
	}
	return v, true
}

func writeU16(v uint16) {
	uart.WriteByte(byte(v))
	uart.WriteByte(byte(v >> 8))
}

func writeU32(v uint32) {
	uart.WriteByte(byte(v))
	uart.WriteByte(byte(v >> 8))
	uart.WriteByte(byte(v >> 16))
	uart.WriteByte(byte(v >> 24))
}

func startCounter() {
	rp.RESETS.RESET.ClearBits(rp.RESETS_RESET_PWM)
	for !rp.RESETS.RESET_DONE.HasBits(rp.RESETS_RESET_DONE_PWM) {
	}
	rp.PWM.CH7_CSR.Set(0)
	rp.PWM.CH7_DIV.Set(1 << 4)
	rp.PWM.CH7_TOP.Set(0xFFFF)
	rp.PWM.CH7_CTR.Set(0)
	rp.PWM.INTR.Set(pwmSlice7Mask)
	rp.PWM.CH7_CSR.Set(rp.PWM_CH7_CSR_EN)
}

func stopCounter() {
	rp.PWM.CH7_CSR.Set(0)
}

func scaleTo16MHz(ticks uint32) uint32 {
	cpuHz := uint64(machine.CPUFrequency())
	return uint32((uint64(ticks)*16_000_000 + cpuHz/2) / cpuHz)
}

func measureWindow(windowMs uint16) {
	cpuHz := uint64(machine.CPUFrequency())
	limitTicks := uint64(windowMs) * (cpuHz / 1000)
	limitOvf := uint32(limitTicks >> 16)
	limitRem := uint16(limitTicks)

	mask := interrupt.Disable()
	startCounter()

	var (
		ovf        uint32
		edges      uint32
		haveRise   bool
		lastRise   uint32
		period     uint32
		high       uint32
		minPeriod  uint32 = 0xFFFFFFFF
		maxPeriod  uint32
		havePeriod bool
		prev       = rp.SIO.GPIO_IN.Get() & pinPWM
	)

	for {
		cur := rp.SIO.GPIO_IN.Get() & pinPWM
		if cur != prev {
			ctr := uint16(rp.PWM.CH7_CTR.Get())
			capOvf := ovf
			if rp.PWM.INTR.Get()&pwmSlice7Mask != 0 {
				rp.PWM.INTR.Set(pwmSlice7Mask)
				ovf++
				if ctr < 0x8000 {
					capOvf = ovf
				}
			}
			ts := capOvf<<16 | uint32(ctr)
			prev = cur
			edges++
			if cur != 0 {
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
			} else if haveRise {
				high = ts - lastRise
			}
		} else if rp.PWM.INTR.Get()&pwmSlice7Mask != 0 {
			rp.PWM.INTR.Set(pwmSlice7Mask)
			ovf++
		}

		if ovf >= limitOvf {
			if ovf > limitOvf || uint16(rp.PWM.CH7_CTR.Get()) >= limitRem {
				break
			}
		}
	}

	var level uint8
	if rp.SIO.GPIO_IN.Get()&pinPWM != 0 {
		level = 1
	}
	stopCounter()
	interrupt.Restore(mask)

	if !havePeriod {
		minPeriod = 0
	}
	uart.WriteByte('M')
	writeU32(edges)
	writeU32(scaleTo16MHz(period))
	writeU32(scaleTo16MHz(high))
	writeU32(scaleTo16MHz(minPeriod))
	writeU32(scaleTo16MHz(maxPeriod))
	uart.WriteByte(level)
}

func measureLatency(targetHigh16 uint32, timeoutMs uint16) {
	cpuHz := uint64(machine.CPUFrequency())
	limitTicks := uint64(timeoutMs) * (cpuHz / 1000)
	limitOvf := uint32(limitTicks >> 16)
	limitRem := uint16(limitTicks)

	targetHigh := uint32(uint64(targetHigh16) * cpuHz / 16_000_000)
	tol := targetHigh / 10
	if tol < 250 {
		tol = 250
	}

	mask := interrupt.Disable()
	startCounter()

	var (
		ovf      uint32
		haveRise bool
		lastRise uint32
		marked   bool
		periods  uint16
		gotHigh  uint32
		matched  uint8
		prev     = rp.SIO.GPIO_IN.Get() & pinPWM
	)

	for {
		in := rp.SIO.GPIO_IN.Get()
		if !marked && in&pinMarker != 0 {
			marked = true
			periods = 0
		}

		cur := in & pinPWM
		if cur != prev {
			ctr := uint16(rp.PWM.CH7_CTR.Get())
			capOvf := ovf
			if rp.PWM.INTR.Get()&pwmSlice7Mask != 0 {
				rp.PWM.INTR.Set(pwmSlice7Mask)
				ovf++
				if ctr < 0x8000 {
					capOvf = ovf
				}
			}
			ts := capOvf<<16 | uint32(ctr)
			prev = cur
			if cur != 0 {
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
		} else if rp.PWM.INTR.Get()&pwmSlice7Mask != 0 {
			rp.PWM.INTR.Set(pwmSlice7Mask)
			ovf++
		}

		if ovf >= limitOvf {
			if ovf > limitOvf || uint16(rp.PWM.CH7_CTR.Get()) >= limitRem {
				break
			}
		}
	}

	stopCounter()
	interrupt.Restore(mask)
	uart.WriteByte('L')
	writeU16(periods)
	writeU32(scaleTo16MHz(gotHigh))
	uart.WriteByte(matched)
}

func main() {
	machine.GP2.Configure(machine.PinConfig{Mode: machine.PinInput})
	machine.GP6.Configure(machine.PinConfig{Mode: machine.PinInput})
	uart.Configure(machine.UARTConfig{BaudRate: ctrlBaud})

	for {
		cmd, err := uart.ReadByte()
		if err != nil {
			continue
		}
		switch cmd {
		case 'P':
			uart.WriteByte('K')
		case 'M':
			win, ok := readU16()
			if !ok {
				break
			}
			measureWindow(win)
		case 'L':
			target, ok := readU32()
			if !ok {
				break
			}
			tout, ok := readU16()
			if !ok {
				break
			}
			measureLatency(target, tout)
		}
	}
}
