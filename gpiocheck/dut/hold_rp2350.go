//go:build tinygo && rp2350

package main

import (
	"device/rp"
	"machine"
	"runtime/volatile"
	"unsafe"
)

const hasPadHold = true

// holdHigh latches the pad high, then makes its function drive low. The pin
// falls if ISO is cleared too early, RP2350 datasheet section 9.7.
func holdHigh(pin machine.Pin) {
	pin.Configure(machine.PinConfig{Mode: machine.PinOutput})
	pin.High()

	pads := (*[48]volatile.Register32)(unsafe.Pointer(&rp.PADS_BANK0.GPIO0))
	pads[pin].SetBits(rp.PADS_BANK0_GPIO0_ISO)

	io := (*[48]struct{ status, ctrl volatile.Register32 })(unsafe.Pointer(rp.IO_BANK0))
	io[pin].ctrl.Set(rp.IO_BANK0_GPIO0_CTRL_FUNCSEL_SIOB_PROC_0 |
		rp.IO_BANK0_GPIO0_CTRL_OUTOVER_LOW<<rp.IO_BANK0_GPIO0_CTRL_OUTOVER_Pos |
		rp.IO_BANK0_GPIO0_CTRL_OEOVER_ENABLE<<rp.IO_BANK0_GPIO0_CTRL_OEOVER_Pos)
}
