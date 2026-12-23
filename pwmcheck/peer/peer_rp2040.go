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

	"github.com/tinygo-org/tinypass/internal/peer"
)

const (
	// Match Pico DUT pins straight across: GP2=PWM, GP6=marker.
	pinPWM    uint32 = 1 << 2
	pinMarker uint32 = 1 << 6
)

func measureWindow(windowMs uint16) {
	cpuHz := uint64(machine.CPUFrequency())
	limitTicks := uint64(windowMs) * (cpuHz / 1000)
	limitOvf := uint32(limitTicks >> 16)
	limitRem := uint16(limitTicks)

	mask := interrupt.Disable()
	peer.StartCounter()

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
			if rp.PWM.INTR.Get()&peer.PWMSlice7Mask != 0 {
				rp.PWM.INTR.Set(peer.PWMSlice7Mask)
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
		} else if rp.PWM.INTR.Get()&peer.PWMSlice7Mask != 0 {
			rp.PWM.INTR.Set(peer.PWMSlice7Mask)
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
	peer.StopCounter()
	interrupt.Restore(mask)

	if !havePeriod {
		minPeriod = 0
	}
	peer.WriteByte('M')
	peer.WriteU32(edges)
	peer.WriteU32(peer.ScaleTo16MHz(period))
	peer.WriteU32(peer.ScaleTo16MHz(high))
	peer.WriteU32(peer.ScaleTo16MHz(minPeriod))
	peer.WriteU32(peer.ScaleTo16MHz(maxPeriod))
	peer.WriteByte(level)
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
	peer.StartCounter()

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
			if rp.PWM.INTR.Get()&peer.PWMSlice7Mask != 0 {
				rp.PWM.INTR.Set(peer.PWMSlice7Mask)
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
		} else if rp.PWM.INTR.Get()&peer.PWMSlice7Mask != 0 {
			rp.PWM.INTR.Set(peer.PWMSlice7Mask)
			ovf++
		}

		if ovf >= limitOvf {
			if ovf > limitOvf || uint16(rp.PWM.CH7_CTR.Get()) >= limitRem {
				break
			}
		}
	}

	peer.StopCounter()
	interrupt.Restore(mask)
	peer.WriteByte('L')
	peer.WriteU16(periods)
	peer.WriteU32(peer.ScaleTo16MHz(gotHigh))
	peer.WriteByte(matched)
}

func main() {
	machine.GP2.Configure(machine.PinConfig{Mode: machine.PinInput})
	machine.GP6.Configure(machine.PinConfig{Mode: machine.PinInput})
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
