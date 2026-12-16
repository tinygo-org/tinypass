//go:build tinygo && rp2040

// Peer firmware for i2scheck on RP2040 (Raspberry Pi Pico).
// Uses PIO0 to capture or drive I2S signals (GP2=SCK, GP3=WS, GP4=SD,
// optional GP5=SDI for duplex, optional GP6=MCK). Control channel is UART0
// on GP0/GP1 at 115200 baud.
package main

import (
	"device/rp"
	"machine"
	"runtime/interrupt"
)

const (
	ctrlBaud  = 115200
	idleSpins = 200000

	pinSCK = 2
	pinWS  = 3
	pinSD  = 4
	pinSDI = 5
	pinMCK = 6

	stdPhilips = 0
	stdMSB     = 1
	stdLSB     = 2

	// PIO0 instruction encodings (RP2040 datasheet section 3.4).
	instrWait0SCK  = 0x2000 | pinSCK // wait 0 gpio 2
	instrWait1SCK  = 0x2080 | pinSCK // wait 1 gpio 2
	instrInPins2   = 0x4002          // in pins, 2
	instrWait0MCK  = 0x2000 | pinMCK // wait 0 gpio 6
	instrWait1MCK  = 0x2080 | pinMCK // wait 1 gpio 6
	instrJmpXDec0  = 0x0040          // jmp x--, 0
	instrMovXInv   = 0xA02B          // mov x, ~null
	instrMovISRX   = 0xA0C1          // mov isr, x
	instrPushNoBlk = 0x8000          // push noblock
	instrSetPindir = 0xE081          // set pindirs, 1
	instrMovPins   = 0xA000          // mov pins, pins
)

var uart = machine.DefaultUART

func readByte() (byte, bool) {
	for i := 0; i < idleSpins; i++ {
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
	lo, ok := readU16()
	if !ok {
		return 0, false
	}
	hi, ok := readU16()
	if !ok {
		return 0, false
	}
	return uint32(lo) | uint32(hi)<<16, true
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

func releasePins() {
	if rp.RESETS.RESET_DONE.HasBits(rp.RESETS_RESET_DONE_PIO0) {
		rp.PIO0.CTRL.Set(0)
	}
	machine.GP2.Configure(machine.PinConfig{Mode: machine.PinInput})
	machine.GP3.Configure(machine.PinConfig{Mode: machine.PinInput})
	machine.GP4.Configure(machine.PinConfig{Mode: machine.PinInput})
	machine.GP5.Configure(machine.PinConfig{Mode: machine.PinInput})
	machine.GP6.Configure(machine.PinConfig{Mode: machine.PinInput})
}

func setGPIOPio0(pin uint32) {
	// FUNCSEL = 6 selects PIO0 (RP2040 datasheet section 2.19.6.1).
	switch pin {
	case 2:
		rp.IO_BANK0.GPIO2_CTRL.Set(6)
	case 3:
		rp.IO_BANK0.GPIO3_CTRL.Set(6)
	case 4:
		rp.IO_BANK0.GPIO4_CTRL.Set(6)
	case 5:
		rp.IO_BANK0.GPIO5_CTRL.Set(6)
	case 6:
		rp.IO_BANK0.GPIO6_CTRL.Set(6)
	}
}

func resetPIO0() {
	rp.RESETS.RESET.SetBits(rp.RESETS_RESET_PIO0)
	rp.RESETS.RESET.ClearBits(rp.RESETS_RESET_PIO0)
	for !rp.RESETS.RESET_DONE.HasBits(rp.RESETS_RESET_DONE_PIO0) {
	}
	rp.PIO0.CTRL.Set(0)
}

func pioSetPinDirOut(sm uint32, pin uint32) {
	pinctrl := (1 << rp.PIO0_SM0_PINCTRL_SET_COUNT_Pos) | (pin << rp.PIO0_SM0_PINCTRL_SET_BASE_Pos)
	if sm == 0 {
		rp.PIO0.SM0_PINCTRL.Set(pinctrl)
		rp.PIO0.SM0_INSTR.Set(instrSetPindir)
	} else {
		rp.PIO0.SM1_PINCTRL.Set(pinctrl)
		rp.PIO0.SM1_INSTR.Set(instrSetPindir)
	}
}

// loadCaptureSM loads the 3-instruction SCK-edge sampler at offset base into sm.
// Each SCK rising edge shifts in 2 bits (bit0=WS, bit1=SD), autopushing 16 edges per word.
func loadCaptureSM(sm uint32, base uint32) {
	setInstr(base+0, instrWait0SCK)
	setInstr(base+1, instrWait1SCK)
	setInstr(base+2, instrInPins2)

	exec := (base << rp.PIO0_SM0_EXECCTRL_WRAP_BOTTOM_Pos) |
		((base + 2) << rp.PIO0_SM0_EXECCTRL_WRAP_TOP_Pos)
	shift := uint32(1)<<rp.PIO0_SM0_SHIFTCTRL_FJOIN_RX_Pos |
		uint32(1)<<rp.PIO0_SM0_SHIFTCTRL_AUTOPUSH_Pos
	pinctrl := uint32(pinWS) << rp.PIO0_SM0_PINCTRL_IN_BASE_Pos

	if sm == 0 {
		rp.PIO0.SM0_CLKDIV.Set(1 << 16)
		rp.PIO0.SM0_EXECCTRL.Set(exec)
		rp.PIO0.SM0_SHIFTCTRL.Set(shift)
		rp.PIO0.SM0_PINCTRL.Set(pinctrl)
		rp.PIO0.SM0_INSTR.Set(base)
	} else {
		rp.PIO0.SM1_CLKDIV.Set(1 << 16)
		rp.PIO0.SM1_EXECCTRL.Set(exec)
		rp.PIO0.SM1_SHIFTCTRL.Set(shift)
		rp.PIO0.SM1_PINCTRL.Set(pinctrl)
		rp.PIO0.SM1_INSTR.Set(base)
	}
}

// loadControllerSM0 loads a 16-bit Philips I2S controller into SM0 at offset 0.
// If driveSD is true, SM0 shifts data bits out on sdPin; otherwise it only drives SCK and WS.
func loadControllerSM0(rateHz uint32, driveSD bool, sdPin uint32) {
	outInstr0 := uint32(0xA042) // nop
	outInstr2 := uint32(0xB042) // nop side 2
	if driveSD {
		outInstr0 = 0x6001 // out pins, 1 side 0
		outInstr2 = 0x7001 // out pins, 1 side 2
	}
	setInstr(0, outInstr0)
	setInstr(1, 0x0840) // jmp x--, 0 side 1
	setInstr(2, outInstr2)
	setInstr(3, 0xF82E) // set x, 14 side 3
	setInstr(4, outInstr2)
	setInstr(5, 0x1844) // jmp x--, 4 side 3
	setInstr(6, outInstr0)
	setInstr(7, 0xE82E) // set x, 14 side 1

	setGPIOPio0(pinSCK)
	setGPIOPio0(pinWS)
	pioSetPinDirOut(0, pinSCK)
	pioSetPinDirOut(0, pinWS)
	if driveSD {
		setGPIOPio0(sdPin)
		pioSetPinDirOut(0, sdPin)
	}

	cpuHz := uint64(machine.CPUFrequency())
	pioHz := uint64(rateHz) * 64
	if pioHz == 0 {
		pioHz = 1
	}
	div256 := (cpuHz*256 + pioHz/2) / pioHz
	if div256 < 256 {
		div256 = 256
	}
	if div256 > 0xFFFFFF {
		div256 = 0xFFFFFF
	}
	rp.PIO0.SM0_CLKDIV.Set(uint32(div256) << 8)
	rp.PIO0.SM0_EXECCTRL.Set((0 << rp.PIO0_SM0_EXECCTRL_WRAP_BOTTOM_Pos) |
		(7 << rp.PIO0_SM0_EXECCTRL_WRAP_TOP_Pos))

	var shift uint32
	if driveSD {
		shift = uint32(1)<<rp.PIO0_SM0_SHIFTCTRL_FJOIN_TX_Pos |
			uint32(1)<<rp.PIO0_SM0_SHIFTCTRL_AUTOPULL_Pos
	}
	rp.PIO0.SM0_SHIFTCTRL.Set(shift)

	pinctrl := uint32(2)<<rp.PIO0_SM0_PINCTRL_SIDESET_COUNT_Pos |
		uint32(pinSCK)<<rp.PIO0_SM0_PINCTRL_SIDESET_BASE_Pos
	if driveSD {
		pinctrl |= uint32(1)<<rp.PIO0_SM0_PINCTRL_OUT_COUNT_Pos |
			sdPin<<rp.PIO0_SM0_PINCTRL_OUT_BASE_Pos
	}
	rp.PIO0.SM0_PINCTRL.Set(pinctrl)
	rp.PIO0.SM0_INSTR.Set(0xE02E) // set x, 14
	rp.PIO0.SM0_INSTR.Set(0x0000) // jmp 0
}

func setInstr(idx, val uint32) {
	switch idx {
	case 0:
		rp.PIO0.INSTR_MEM0.Set(val)
	case 1:
		rp.PIO0.INSTR_MEM1.Set(val)
	case 2:
		rp.PIO0.INSTR_MEM2.Set(val)
	case 3:
		rp.PIO0.INSTR_MEM3.Set(val)
	case 4:
		rp.PIO0.INSTR_MEM4.Set(val)
	case 5:
		rp.PIO0.INSTR_MEM5.Set(val)
	case 6:
		rp.PIO0.INSTR_MEM6.Set(val)
	case 7:
		rp.PIO0.INSTR_MEM7.Set(val)
	case 8:
		rp.PIO0.INSTR_MEM8.Set(val)
	case 9:
		rp.PIO0.INSTR_MEM9.Set(val)
	case 10:
		rp.PIO0.INSTR_MEM10.Set(val)
	}
}

func maskBits(bits uint8) uint32 {
	if bits >= 32 {
		return 0xFFFFFFFF
	}
	return (uint32(1) << bits) - 1
}

func decodeSlot(raw uint32, slotBits, dataBits, std uint8, nextFirstSD uint32) uint32 {
	if slotBits == 0 {
		return 0
	}
	if slotBits > 32 {
		slotBits = 32
	}
	if dataBits == 0 || dataBits > slotBits {
		dataBits = slotBits
	}
	switch std {
	case stdPhilips:
		w := ((raw << 1) | (nextFirstSD & 1)) & maskBits(slotBits)
		return w >> (slotBits - dataBits)
	case stdMSB:
		w := raw & maskBits(slotBits)
		return w >> (slotBits - dataBits)
	case stdLSB:
		return raw & maskBits(dataBits)
	default:
		return raw & maskBits(dataBits)
	}
}

// measureClocks handles 'M' windowMs16.
// Measures SCK and WS rising edges, elapsed us, min/max bits per WS half-period,
// and maximum WS period gap in us.
func measureClocks(windowMs uint16) {
	releasePins()
	resetPIO0()
	loadCaptureSM(0, 0)
	uart.WriteByte('K')

	windowUS := uint32(windowMs) * 1000
	if windowUS == 0 {
		windowUS = 50_000
	}

	mask := interrupt.Disable()
	rp.PIO0.CTRL.Set(1 << 0)

	startUS := rp.TIMER.TIMERAWL.Get()
	var (
		sckEdges    uint32
		wsEdges     uint32
		firstEdgeUS uint32
		lastEdgeUS  uint32
		lastWsUS    uint32
		maxWsGapUS  uint32
		havePrevWS  bool
		prevWS      uint32
		slotCount   uint16
		synced      bool
		minSlot     uint16 = 0xFFFF
		maxSlot     uint16
	)

	for {
		now := rp.TIMER.TIMERAWL.Get()
		if now-startUS >= windowUS {
			break
		}
		if rp.PIO0.FSTAT.Get()&(1<<(rp.PIO0_FSTAT_RXEMPTY_Pos+0)) != 0 {
			continue
		}
		word := rp.PIO0.RXF0.Get()
		if sckEdges == 0 {
			firstEdgeUS = now
		}
		lastEdgeUS = now

		for k := 0; k < 16; k++ {
			shift := uint(30 - 2*k)
			ws := (word >> shift) & 1
			sckEdges++
			if !havePrevWS {
				havePrevWS = true
				prevWS = ws
				slotCount = 1
				continue
			}
			if ws != prevWS {
				if synced {
					if slotCount < minSlot {
						minSlot = slotCount
					}
					if slotCount > maxSlot {
						maxSlot = slotCount
					}
				}
				synced = true
				if prevWS == 0 && ws == 1 {
					wsEdges++
					if lastWsUS != 0 {
						gap := now - lastWsUS
						if gap > maxWsGapUS {
							maxWsGapUS = gap
						}
					}
					lastWsUS = now
				}
				prevWS = ws
				slotCount = 1
			} else {
				slotCount++
			}
		}
	}

	rp.PIO0.CTRL.Set(0)
	interrupt.Restore(mask)
	releasePins()

	var elapsedUS uint32
	if sckEdges > 0 {
		elapsedUS = lastEdgeUS - firstEdgeUS
	}
	if minSlot == 0xFFFF {
		minSlot = 0
	}

	uart.WriteByte('M')
	writeU32(sckEdges)
	writeU32(wsEdges)
	writeU32(elapsedUS)
	writeU16(minSlot)
	writeU16(maxSlot)
	writeU32(maxWsGapUS)
}

type captureResult struct {
	got        uint16
	nonZero    uint16
	frames     [4][2]uint32
	minSlot    uint16
	maxSlot    uint16
	maxWsGapUS uint32
}

// runCapture drains rxSM (0 or 1) and decodes stereo frames.
func runCapture(rxSM uint32, maxFrames uint16, dataBits, std uint8, timeoutMs uint16) captureResult {
	var res captureResult
	res.minSlot = 0xFFFF

	timeoutUS := uint32(timeoutMs) * 1000
	if timeoutUS == 0 {
		timeoutUS = 500_000
	}
	if maxFrames == 0 {
		maxFrames = 64
	}

	rxEmptyBit := uint32(1) << (rp.PIO0_FSTAT_RXEMPTY_Pos + rxSM)
	startUS := rp.TIMER.TIMERAWL.Get()

	var (
		havePrevWS bool
		prevWS     uint32
		synced     bool
		raw        uint32
		slotCount  uint16
		haveLeft   bool
		leftVal    uint32
		lastWsUS   uint32
	)

	for res.got < maxFrames {
		now := rp.TIMER.TIMERAWL.Get()
		if now-startUS >= timeoutUS {
			break
		}
		if rp.PIO0.FSTAT.Get()&rxEmptyBit != 0 {
			continue
		}
		var word uint32
		if rxSM == 0 {
			word = rp.PIO0.RXF0.Get()
		} else {
			word = rp.PIO0.RXF1.Get()
		}

		for k := 0; k < 16; k++ {
			shift := uint(30 - 2*k)
			ws := (word >> shift) & 1
			sd := (word >> (shift + 1)) & 1

			if !havePrevWS {
				havePrevWS = true
				prevWS = ws
				raw = sd
				slotCount = 1
				continue
			}

			if ws != prevWS {
				if synced {
					if slotCount < res.minSlot {
						res.minSlot = slotCount
					}
					if slotCount > res.maxSlot {
						res.maxSlot = slotCount
					}
					val := decodeSlot(raw, uint8(slotCount), dataBits, std, sd)
					if prevWS == 0 {
						leftVal = val
						haveLeft = true
					} else if haveLeft {
						if lastWsUS != 0 {
							gap := now - lastWsUS
							if gap > res.maxWsGapUS {
								res.maxWsGapUS = gap
							}
						}
						lastWsUS = now
						if leftVal != 0 || val != 0 {
							if res.nonZero < 4 {
								res.frames[res.nonZero][0] = leftVal
								res.frames[res.nonZero][1] = val
							}
							res.nonZero++
						}
						res.got++
						haveLeft = false
						if res.got >= maxFrames {
							break
						}
					}
				}
				synced = true
				prevWS = ws
				raw = sd
				slotCount = 1
			} else {
				raw = (raw << 1) | sd
				slotCount++
			}
		}
	}

	if res.minSlot == 0xFFFF {
		res.minSlot = 0
	}
	return res
}

func writeCaptureReply(tag byte, res captureResult) {
	uart.WriteByte(tag)
	writeU16(res.got)
	writeU16(res.nonZero)
	for i := 0; i < 4; i++ {
		writeU32(res.frames[i][0])
		writeU32(res.frames[i][1])
	}
	writeU16(res.minSlot)
	writeU16(res.maxSlot)
	writeU32(res.maxWsGapUS)
}

// captureTarget handles 'C' maxFrames16 dataBits8 std8 timeoutMs16.
func captureTarget(maxFrames uint16, dataBits, std uint8, timeoutMs uint16) {
	releasePins()
	resetPIO0()
	loadCaptureSM(0, 0)
	uart.WriteByte('K')

	mask := interrupt.Disable()
	rp.PIO0.CTRL.Set(1 << 0)
	res := runCapture(0, maxFrames, dataBits, std, timeoutMs)
	rp.PIO0.CTRL.Set(0)
	interrupt.Restore(mask)
	releasePins()

	writeCaptureReply('C', res)
}

// streamCheck handles 'S' frames16 baseLeft16 baseRight16 timeoutMs16.
// Captures continuous 16-bit Philips frames, locks onto the incrementing
// sequence (left = baseLeft + i, right = baseRight + i), and counts drops,
// repeats, and maximum WS gap.
func streamCheck(wantFrames, baseLeft, baseRight, timeoutMs uint16) {
	releasePins()
	resetPIO0()
	loadCaptureSM(0, 0)
	uart.WriteByte('K')

	timeoutUS := uint32(timeoutMs) * 1000
	if timeoutUS == 0 {
		timeoutUS = 1_000_000
	}

	mask := interrupt.Disable()
	rp.PIO0.CTRL.Set(1 << 0)

	startUS := rp.TIMER.TIMERAWL.Get()
	var (
		havePrevWS bool
		prevWS     uint32
		synced     bool
		raw        uint32
		slotCount  uint16
		haveLeft   bool
		leftVal    uint32
		lastWsUS   uint32
		maxWsGapUS uint32

		locked  bool
		expect  uint16
		matched uint16
		drops   uint16
		repeats uint16
		split   uint16
		got     uint16
	)

	for matched < wantFrames {
		now := rp.TIMER.TIMERAWL.Get()
		if now-startUS >= timeoutUS {
			break
		}
		if rp.PIO0.FSTAT.Get()&(1<<(rp.PIO0_FSTAT_RXEMPTY_Pos+0)) != 0 {
			continue
		}
		word := rp.PIO0.RXF0.Get()

		for k := 0; k < 16; k++ {
			shift := uint(30 - 2*k)
			ws := (word >> shift) & 1
			sd := (word >> (shift + 1)) & 1

			if !havePrevWS {
				havePrevWS = true
				prevWS = ws
				raw = sd
				slotCount = 1
				continue
			}

			if ws != prevWS {
				if synced {
					val := decodeSlot(raw, uint8(slotCount), 16, stdPhilips, sd)
					if prevWS == 0 {
						leftVal = val
						haveLeft = true
					} else if haveLeft {
						got++
						if lastWsUS != 0 {
							gap := now - lastWsUS
							if gap > maxWsGapUS {
								maxWsGapUS = gap
							}
						}
						lastWsUS = now

						l16 := uint16(leftVal)
						r16 := uint16(val)
						if !locked {
							idxL := l16 - baseLeft
							idxR := r16 - baseRight
							if idxL == idxR && idxL < wantFrames {
								locked = true
								expect = idxL + 1
								matched = 1
							}
						} else {
							idxL := l16 - baseLeft
							idxR := r16 - baseRight
							if idxL == idxR {
								if idxL == expect {
									matched++
									expect++
								} else if idxL < expect {
									repeats++
								} else {
									drops += idxL - expect
									matched++
									expect = idxL + 1
								}
							} else {
								// Silence or a corrupt frame. The next sample is still expect.
								drops++
								if l16 != 0 && r16 != 0 {
									split++
								}
							}
						}
						haveLeft = false
						if matched >= wantFrames {
							break
						}
					}
				}
				synced = true
				prevWS = ws
				raw = sd
				slotCount = 1
			} else {
				raw = (raw << 1) | sd
				slotCount++
			}
		}
	}

	rp.PIO0.CTRL.Set(0)
	interrupt.Restore(mask)
	releasePins()

	uart.WriteByte('S')
	writeU16(got)
	writeU16(matched)
	writeU16(drops)
	writeU16(repeats)
	writeU32(maxWsGapUS)
	writeU16(split)
}

// controllerTX handles 'T' rateHz32 frames16 baseLeft16 baseRight16 pinSel8.
// Drives SCK, WS, and SD (GP4 if pinSel==0, GP5 if pinSel==1) in 16-bit
// Philips I2S mode with incrementing frames.
func controllerTX(rateHz uint32, frames, baseLeft, baseRight uint16, pinSel uint8) {
	releasePins()
	resetPIO0()
	sdPin := uint32(pinSD)
	if pinSel != 0 {
		sdPin = pinSDI
	}
	loadControllerSM0(rateHz, true, sdPin)
	uart.WriteByte('K')

	mask := interrupt.Disable()
	var sent uint16
	txFullBit := uint32(1) << (rp.PIO0_FSTAT_TXFULL_Pos + 0)

	// Preload FIFO before enabling SM0.
	for sent < frames && rp.PIO0.FSTAT.Get()&txFullBit == 0 {
		l := uint32(baseLeft + sent)
		r := uint32(baseRight + sent)
		rp.PIO0.TXF0.Set((l << 16) | r)
		sent++
	}
	rp.PIO0.CTRL.Set(1 << 0)

	for sent < frames {
		if rp.PIO0.FSTAT.Get()&txFullBit != 0 {
			continue
		}
		l := uint32(baseLeft + sent)
		r := uint32(baseRight + sent)
		rp.PIO0.TXF0.Set((l << 16) | r)
		sent++
	}

	// Wait for TX FIFO to drain.
	txEmptyBit := uint32(1) << (rp.PIO0_FSTAT_TXEMPTY_Pos + 0)
	drainStart := rp.TIMER.TIMERAWL.Get()
	for rp.PIO0.FSTAT.Get()&txEmptyBit == 0 {
		if rp.TIMER.TIMERAWL.Get()-drainStart > 50_000 {
			break
		}
	}

	rp.PIO0.CTRL.Set(0)
	interrupt.Restore(mask)
	releasePins()

	uart.WriteByte('T')
	writeU16(sent)
}

// extClockCapture handles 'E' rateHz32 maxFrames16 timeoutMs16.
// Drives SCK and WS on SM0 while capturing SD on GP4 with SM1.
func extClockCapture(rateHz uint32, maxFrames, timeoutMs uint16) {
	releasePins()
	resetPIO0()
	loadControllerSM0(rateHz, false, pinSD)
	loadCaptureSM(1, 8)
	uart.WriteByte('K')

	mask := interrupt.Disable()
	rp.PIO0.CTRL.Set((1 << 0) | (1 << 1))
	res := runCapture(1, maxFrames, 16, stdPhilips, timeoutMs)
	rp.PIO0.CTRL.Set(0)
	interrupt.Restore(mask)
	releasePins()

	writeCaptureReply('E', res)
}

// setLoopback handles 'L' enable8.
// Copies GP4 (SDO) to GP5 (SDI) in PIO0 hardware for full-duplex testing.
func setLoopback(enable uint8) {
	releasePins()
	if enable != 0 {
		resetPIO0()
		setInstr(0, instrMovPins)
		setGPIOPio0(pinSDI)
		pioSetPinDirOut(0, pinSDI)
		rp.PIO0.SM0_CLKDIV.Set(1 << 16)
		rp.PIO0.SM0_EXECCTRL.Set(0)
		rp.PIO0.SM0_PINCTRL.Set((pinSD << rp.PIO0_SM0_PINCTRL_IN_BASE_Pos) |
			(1 << rp.PIO0_SM0_PINCTRL_OUT_COUNT_Pos) |
			(pinSDI << rp.PIO0_SM0_PINCTRL_OUT_BASE_Pos))
		rp.PIO0.SM0_INSTR.Set(0)
		rp.PIO0.CTRL.Set(1 << 0)
	}
	uart.WriteByte('K')
}

// measureMCK handles 'K' windowMs16.
// Counts rising edges on GP6 (MCK) using PIO0 SM0 scratch register X.
func measureMCK(windowMs uint16) {
	releasePins()
	resetPIO0()
	setInstr(0, instrWait0MCK)
	setInstr(1, instrWait1MCK)
	setInstr(2, instrJmpXDec0)

	rp.PIO0.SM0_CLKDIV.Set(1 << 16)
	rp.PIO0.SM0_EXECCTRL.Set((0 << rp.PIO0_SM0_EXECCTRL_WRAP_BOTTOM_Pos) |
		(2 << rp.PIO0_SM0_EXECCTRL_WRAP_TOP_Pos))
	rp.PIO0.SM0_SHIFTCTRL.Set(0)
	rp.PIO0.SM0_PINCTRL.Set(0)
	rp.PIO0.SM0_INSTR.Set(instrMovXInv)
	rp.PIO0.SM0_INSTR.Set(0)

	uart.WriteByte('K')

	windowUS := uint32(windowMs) * 1000
	if windowUS == 0 {
		windowUS = 50_000
	}

	mask := interrupt.Disable()
	startUS := rp.TIMER.TIMERAWL.Get()
	rp.PIO0.CTRL.Set(1 << 0)
	for rp.TIMER.TIMERAWL.Get()-startUS < windowUS {
	}
	rp.PIO0.CTRL.Set(0)
	elapsedUS := rp.TIMER.TIMERAWL.Get() - startUS
	rp.PIO0.SM0_INSTR.Set(instrMovISRX)
	rp.PIO0.SM0_INSTR.Set(instrPushNoBlk)
	rem := rp.PIO0.RXF0.Get()
	interrupt.Restore(mask)
	releasePins()

	edges := 0xFFFFFFFF - rem
	uart.WriteByte('K')
	writeU32(edges)
	writeU32(elapsedUS)
}

func main() {
	releasePins()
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
			windowMs, ok := readU16()
			if !ok {
				break
			}
			measureClocks(windowMs)
		case 'C':
			maxFrames, ok := readU16()
			if !ok {
				break
			}
			dataBits, ok := readByte()
			if !ok {
				break
			}
			std, ok := readByte()
			if !ok {
				break
			}
			timeoutMs, ok := readU16()
			if !ok {
				break
			}
			captureTarget(maxFrames, dataBits, std, timeoutMs)
		case 'S':
			frames, ok := readU16()
			if !ok {
				break
			}
			baseL, ok := readU16()
			if !ok {
				break
			}
			baseR, ok := readU16()
			if !ok {
				break
			}
			timeoutMs, ok := readU16()
			if !ok {
				break
			}
			streamCheck(frames, baseL, baseR, timeoutMs)
		case 'T':
			rateHz, ok := readU32()
			if !ok {
				break
			}
			frames, ok := readU16()
			if !ok {
				break
			}
			baseL, ok := readU16()
			if !ok {
				break
			}
			baseR, ok := readU16()
			if !ok {
				break
			}
			pinSel, ok := readByte()
			if !ok {
				break
			}
			controllerTX(rateHz, frames, baseL, baseR, pinSel)
		case 'E':
			rateHz, ok := readU32()
			if !ok {
				break
			}
			maxFrames, ok := readU16()
			if !ok {
				break
			}
			timeoutMs, ok := readU16()
			if !ok {
				break
			}
			extClockCapture(rateHz, maxFrames, timeoutMs)
		case 'L':
			enable, ok := readByte()
			if !ok {
				break
			}
			setLoopback(enable)
		case 'K':
			windowMs, ok := readU16()
			if !ok {
				break
			}
			measureMCK(windowMs)
		}
	}
}
