//go:build tinygo && rp2040

// RP2040 (Raspberry Pi Pico) peer. I2C0 target on GP4/GP5, GP7 as an
// open-drain fault pin wired to SDA, control UART0 on GP0/GP1.
package main

import (
	"device/rp"
	"machine"
	"time"
)

const (
	idleSpins = 200000
	faultPin  = machine.GP7
)

var (
	inRead       bool
	curRestarts  uint8
	lastRestarts uint8
)

func disableI2C() {
	rp.I2C0.IC_ENABLE.Set(0)
	for i := 0; i < 10000 && rp.I2C0.IC_ENABLE_STATUS.Get()&1 != 0; i++ {
	}
}

func peerInit() {
	faultPin.Configure(machine.PinConfig{Mode: machine.PinInput})
}

func restartCount() byte {
	return lastRestarts
}

func enablePeer() {
	resetState()
	inRead = false
	curRestarts = 0
	lastRestarts = 0
	_ = machine.I2C0.Configure(machine.I2CConfig{
		Frequency: 400_000,
		SDA:       machine.GP4,
		SCL:       machine.GP5,
		Mode:      machine.I2CModeTarget,
	})
	_ = machine.I2C0.Listen(twiAddr)
	rp.I2C0.IC_CLR_INTR.Get()
}

func servicePeer() {
	bus := rp.I2C0
	if bus.IC_ENABLE_STATUS.Get()&1 == 0 {
		return
	}

	const activeMask = rp.I2C0_IC_RAW_INTR_STAT_RD_REQ |
		rp.I2C0_IC_RAW_INTR_STAT_RX_DONE |
		rp.I2C0_IC_RAW_INTR_STAT_STOP_DET |
		rp.I2C0_IC_RAW_INTR_STAT_RESTART_DET |
		rp.I2C0_IC_RAW_INTR_STAT_TX_ABRT

	for spins := 0; spins < 50000; spins++ {
		if bus.IC_ENABLE_STATUS.Get()&1 == 0 {
			return
		}

		// Drain RX FIFO before RD_REQ so a repeated START register write
		// updates regPtr before the first read byte is queued.
		for bus.IC_RXFLR.Get() > 0 {
			spins = 0
			if gotByte(byte(bus.IC_DATA_CMD.Get())) {
				disableI2C()
				return
			}
		}

		stat := bus.IC_RAW_INTR_STAT.Get()

		if stat&rp.I2C0_IC_RAW_INTR_STAT_RESTART_DET != 0 {
			spins = 0
			curRestarts++
			bus.IC_CLR_RESTART_DET.Get()
		}

		if stat&rp.I2C0_IC_RAW_INTR_STAT_STOP_DET != 0 {
			// Reset regPtr on STOP so combined Tx must use repeated START
			// (UM10204 rev 7 section 3.1.10).
			spins = 0
			expectReg = true
			inRead = false
			regPtr = 0
			lastRestarts = curRestarts
			curRestarts = 0
			bus.IC_CLR_STOP_DET.Get()
			if bus.IC_RXFLR.Get() == 0 && stat&rp.I2C0_IC_RAW_INTR_STAT_RD_REQ == 0 {
				return
			}
		}

		if stat&rp.I2C0_IC_RAW_INTR_STAT_RD_REQ != 0 {
			spins = 0
			if !inRead {
				inRead = true
				lastTxCount = 0
				lastTxNack = 0
			}
			if stat&rp.I2C0_IC_RAW_INTR_STAT_TX_ABRT != 0 {
				bus.IC_CLR_TX_ABRT.Get()
			}
			if stretchTicks > 0 && lastTxCount == 0 {
				time.Sleep(time.Duration(stretchTicks) * 10 * time.Millisecond)
				stretchTicks = 0
			}
			if holdNextRead && lastTxCount >= 1 {
				holdNextRead = false
				// Stretch SCL past the DUT timeout so it hits CPUReset, then
				// shift 0x00 so SDA stays low across reboot.
				time.Sleep(60 * time.Millisecond)
				bus.IC_DATA_CMD.Set(0x00)
				bus.IC_CLR_RD_REQ.Get()
				return
			}
			bus.IC_DATA_CMD.Set(uint32(nextReadByte()))
			bus.IC_CLR_RD_REQ.Get()
		}

		if stat&rp.I2C0_IC_RAW_INTR_STAT_RX_DONE != 0 {
			// Controller NACKed the last transmitted byte (RP2040 datasheet 4.3.10.1.3).
			spins = 0
			lastTxNack = 1
			inRead = false
			bus.IC_CLR_RX_DONE.Get()
		}

		if stat&rp.I2C0_IC_RAW_INTR_STAT_TX_ABRT != 0 {
			spins = 0
			bus.IC_CLR_TX_ABRT.Get()
		}

		if bus.IC_STATUS.Get()&rp.I2C0_IC_STATUS_SLV_ACTIVITY == 0 &&
			bus.IC_RXFLR.Get() == 0 &&
			bus.IC_RAW_INTR_STAT.Get()&activeMask == 0 {
			return
		}
	}
}

func setFaultLow(hold bool) {
	if hold {
		disableI2C()
		faultPin.Configure(machine.PinConfig{Mode: machine.PinOutput})
		faultPin.Low()
	} else {
		faultPin.Configure(machine.PinConfig{Mode: machine.PinInput})
		enablePeer()
	}
}

// holdBusBusy acts as another controller that owns the bus. It sends a START,
// holds SCL low for ms milliseconds, then sends a STOP.
func holdBusBusy(ms uint8) {
	sda, scl := machine.GP4, machine.GP5
	release := machine.PinConfig{Mode: machine.PinInputPullup}
	drive := machine.PinConfig{Mode: machine.PinOutput}
	disableI2C()
	sda.Configure(release)
	scl.Configure(release)
	busyWait(20 * time.Microsecond)
	sda.Configure(drive)
	busyWait(20 * time.Microsecond)
	scl.Configure(drive)
	time.Sleep(time.Duration(ms) * time.Millisecond)
	scl.Configure(release)
	busyWait(20 * time.Microsecond)
	sda.Configure(release)
	busyWait(20 * time.Microsecond)
	enablePeer()
}
