//go:build tinygo && rp2040

// Peer firmware for i2ccheck on RP2040 (Raspberry Pi Pico).
// Runs hardware I2C0 in target mode at address 0x42 on GP4/GP5, with GP7 as an
// open-drain stuck-bus fault pin wired to SDA. Control channel is UART0 on
// GP0/GP1 at 115200 baud.
package main

import (
	"device/rp"
	"machine"
	"time"
)

const (
	ctrlBaud  = 115200
	idleSpins = 200000
	twiAddr   = 0x42
	faultPin  = machine.GP7
)

var (
	uart = machine.DefaultUART

	ram            [32]byte
	regPtr         uint8
	expectReg      = true
	wroteData      bool
	inRead         bool
	lastWriteCount uint8
	lastTxCount    uint8
	lastTxNack     uint8
	dropAfter      uint8
	holdNextRead   bool
	curRestarts    uint8
	lastRestarts   uint8
)

func idByte(i uint8) byte {
	return byte(0xA0 + i)
}

func readReg(r uint8) byte {
	switch {
	case r < 0x10:
		return idByte(r)
	case r >= 0x10 && r < 0x30:
		return ram[r-0x10]
	case r == 0x30:
		return lastWriteCount
	default:
		return 0xFF
	}
}

func disableI2C() {
	rp.I2C0.IC_ENABLE.Set(0)
	for i := 0; i < 10000 && rp.I2C0.IC_ENABLE_STATUS.Get()&1 != 0; i++ {
	}
}

func enableI2C() {
	dropAfter = 0
	holdNextRead = false
	expectReg = true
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

func serviceI2C() {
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
			b := byte(bus.IC_DATA_CMD.Get())
			if expectReg {
				regPtr = b
				expectReg = false
				wroteData = false
			} else {
				if !wroteData {
					lastWriteCount = 0
					wroteData = true
				}
				if regPtr >= 0x10 && regPtr < 0x30 {
					ram[regPtr-0x10] = b
				}
				regPtr++
				lastWriteCount++
				if dropAfter > 0 && lastWriteCount >= dropAfter {
					dropAfter = 0
					disableI2C()
					return
				}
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
			if holdNextRead && lastTxCount >= 1 {
				holdNextRead = false
				// Stretch SCL past the DUT timeout so it hits CPUReset, then
				// shift 0x00 so SDA stays low across reboot.
				time.Sleep(60 * time.Millisecond)
				bus.IC_DATA_CMD.Set(0x00)
				bus.IC_CLR_RD_REQ.Get()
				return
			}
			bus.IC_DATA_CMD.Set(uint32(readReg(regPtr)))
			regPtr++
			lastTxCount++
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

func readByte() (byte, bool) {
	for i := 0; i < idleSpins; i++ {
		serviceI2C()
		if b, err := uart.ReadByte(); err == nil {
			return b, true
		}
	}
	return 0, false
}

func setFaultLow(hold bool) {
	if hold {
		disableI2C()
		faultPin.Configure(machine.PinConfig{Mode: machine.PinOutput})
		faultPin.Low()
	} else {
		faultPin.Configure(machine.PinConfig{Mode: machine.PinInput})
		enableI2C()
	}
}

func main() {
	faultPin.Configure(machine.PinConfig{Mode: machine.PinInput})
	uart.Configure(machine.UARTConfig{BaudRate: ctrlBaud})
	enableI2C()

	for {
		serviceI2C()
		cmd, err := uart.ReadByte()
		if err != nil {
			continue
		}
		switch cmd {
		case 'P':
			uart.WriteByte('K')
		case 'S':
			uart.WriteByte('S')
			uart.WriteByte(lastTxCount)
			uart.WriteByte(lastTxNack)
			uart.WriteByte(lastWriteCount)
		case 'L':
			hold, ok := readByte()
			if !ok {
				break
			}
			setFaultLow(hold != 0)
			uart.WriteByte('K')
		case 'D':
			n, ok := readByte()
			if !ok {
				break
			}
			if n == 0 {
				enableI2C()
			} else {
				dropAfter = n
			}
			uart.WriteByte('K')
		case 'E':
			enableI2C()
			uart.WriteByte('K')
		case 'H':
			holdNextRead = true
			uart.WriteByte('K')
		case 'R':
			uart.WriteByte('R')
			uart.WriteByte(lastRestarts)
		}
	}
}
