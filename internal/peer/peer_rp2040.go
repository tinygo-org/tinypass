//go:build tinygo && rp2040

package peer

import (
	"device/rp"
	"machine"
)

const (
	readTimeoutUS        = 200_000
	PWMSlice7Mask uint32 = 1 << 7
)

func ReadByte() (byte, bool) {
	startUS := rp.TIMER.TIMERAWL.Get()
	for rp.TIMER.TIMERAWL.Get()-startUS < readTimeoutUS {
		if b, err := UART.ReadByte(); err == nil {
			return b, true
		}
	}
	return 0, false
}

func StartCounter() {
	rp.RESETS.RESET.ClearBits(rp.RESETS_RESET_PWM)
	for !rp.RESETS.RESET_DONE.HasBits(rp.RESETS_RESET_DONE_PWM) {
	}
	rp.PWM.CH7_CSR.Set(0)
	rp.PWM.CH7_DIV.Set(1 << 4)
	rp.PWM.CH7_TOP.Set(0xFFFF)
	rp.PWM.CH7_CTR.Set(0)
	rp.PWM.INTR.Set(PWMSlice7Mask)
	rp.PWM.CH7_CSR.Set(rp.PWM_CH7_CSR_EN)
}

func StopCounter() {
	rp.PWM.CH7_CSR.Set(0)
}

func ScaleTo16MHz(ticks uint32) uint32 {
	cpuHz := uint64(machine.CPUFrequency())
	return uint32((uint64(ticks)*16_000_000 + cpuHz/2) / cpuHz)
}

func ScaleFrom16MHz(ticks16 uint16) uint32 {
	cpuHz := uint64(machine.CPUFrequency())
	return uint32((uint64(ticks16)*cpuHz + 8_000_000) / 16_000_000)
}
