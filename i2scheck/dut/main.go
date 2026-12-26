//go:build tinygo

// DUT firmware for the I2S hardware test. Runs controller and target tests
// against an RP2040 Raspberry Pi Pico peer running PIO0.
package main

import (
	"machine"
	"time"

	"github.com/tinygo-org/tinypass/internal/dut"
)

const (
	stdPhilips = 0
	stdMSB     = 1
	stdLSB     = 2
)

func withinPct(got, want, pct uint32) bool {
	if want == 0 {
		return got == 0
	}
	var diff uint32
	if got > want {
		diff = got - want
	} else {
		diff = want - got
	}
	return uint64(diff)*100 <= uint64(want)*uint64(pct)
}

func main() {
	dut.ConfigureLink(dut.CtrlBaud)

	for {
		cmd := dut.WaitStart('g', 'd', 'm', 'a')
		runDuplex := cmd == 'd' || cmd == 'a'
		runMCLK := cmd == 'm' || cmd == 'a'
		runSuite(runDuplex, runMCLK)
		dut.DrainSerial()
		println("DONE")
	}
}

// Text of errI2SUnsupported in machine_esp32xx_i2s.go and machine_nrf52xxx_i2s.go.
const errUnsupportedText = "i2s: unsupported configuration"

func configure(name string, cfg machine.I2SConfig) bool {
	err := i2sBus.Configure(cfg)
	if err == nil {
		return true
	}
	if err.Error() == errUnsupportedText {
		dut.Skip(name, "unsupported by driver")
	} else {
		dut.Fail(name, "configure err="+dut.ErrText(err))
	}
	return false
}

type measureReply struct {
	sckEdges   uint32
	wsEdges    uint32
	elapsedUS  uint32
	minSlot    uint16
	maxSlot    uint16
	maxWsGapUS uint32
	ok         bool
}

func peerMeasure(windowMs uint16) measureReply {
	var r measureReply
	dut.DrainLink()
	dut.Cmd('M').U16(windowMs)
	dut.Send()
	if b, ok := dut.ReadLinkByte(300 * time.Millisecond); !ok || b != 'K' {
		return r
	}
	var buf [21]byte
	if !dut.ReadLinkBytes(buf[:], time.Duration(windowMs)*time.Millisecond+500*time.Millisecond) || buf[0] != 'M' {
		return r
	}
	r.sckEdges = dut.GetU32(buf[1:5])
	r.wsEdges = dut.GetU32(buf[5:9])
	r.elapsedUS = dut.GetU32(buf[9:13])
	r.minSlot = dut.GetU16(buf[13:15])
	r.maxSlot = dut.GetU16(buf[15:17])
	r.maxWsGapUS = dut.GetU32(buf[17:21])
	r.ok = true
	return r
}

type captureReply struct {
	got        uint16
	nonZero    uint16
	frames     [4][2]uint32
	minSlot    uint16
	maxSlot    uint16
	maxWsGapUS uint32
	ok         bool
}

func readCaptureReply(tag byte, timeout time.Duration) captureReply {
	var r captureReply
	var buf [45]byte
	if !dut.ReadLinkBytes(buf[:], timeout) || buf[0] != tag {
		return r
	}
	r.got = dut.GetU16(buf[1:3])
	r.nonZero = dut.GetU16(buf[3:5])
	off := 5
	for i := 0; i < 4; i++ {
		r.frames[i][0] = dut.GetU32(buf[off : off+4])
		r.frames[i][1] = dut.GetU32(buf[off+4 : off+8])
		off += 8
	}
	r.minSlot = dut.GetU16(buf[37:39])
	r.maxSlot = dut.GetU16(buf[39:41])
	r.maxWsGapUS = dut.GetU32(buf[41:45])
	r.ok = true
	return r
}

// ESP32 start() sends 3 buffers of 128 words of silence first, 384 frames at 16 bits.
// See TinyGo src/machine/machine_esp32xx_i2s.go, i2sDescCount and i2sBufferWords.
const captureFrames = 640

func startPeerCapture(maxFrames uint16, dataBits, std uint8, timeoutMs uint16) bool {
	dut.DrainLink()
	dut.Cmd('C').U16(maxFrames).Byte(dataBits).Byte(std).U16(timeoutMs)
	dut.Send()
	b, ok := dut.ReadLinkByte(300 * time.Millisecond)
	return ok && b == 'K'
}

func startPeerStream(frames, baseL, baseR, timeoutMs uint16) bool {
	dut.DrainLink()
	dut.Cmd('S').U16(frames).U16(baseL).U16(baseR).U16(timeoutMs)
	dut.Send()
	b, ok := dut.ReadLinkByte(300 * time.Millisecond)
	return ok && b == 'K'
}

type streamReply struct {
	got        uint16
	matched    uint16
	drops      uint16
	repeats    uint16
	maxWsGapUS uint32
	split      uint16
	ok         bool
}

func readStreamReply(timeout time.Duration) streamReply {
	var r streamReply
	var buf [15]byte
	if !dut.ReadLinkBytes(buf[:], timeout) || buf[0] != 'S' {
		return r
	}
	r.got = dut.GetU16(buf[1:3])
	r.matched = dut.GetU16(buf[3:5])
	r.drops = dut.GetU16(buf[5:7])
	r.repeats = dut.GetU16(buf[7:9])
	r.maxWsGapUS = dut.GetU32(buf[9:13])
	r.split = dut.GetU16(buf[13:15])
	r.ok = true
	return r
}

func startPeerControllerTX(rateHz uint32, frames, baseL, baseR uint16, pinSel uint8) bool {
	dut.DrainLink()
	dut.Cmd('T').U32(rateHz).U16(frames).U16(baseL).U16(baseR).Byte(pinSel)
	dut.Send()
	b, ok := dut.ReadLinkByte(300 * time.Millisecond)
	return ok && b == 'K'
}

func finishPeerControllerTX(timeout time.Duration) (uint16, bool) {
	var buf [3]byte
	if !dut.ReadLinkBytes(buf[:], timeout) || buf[0] != 'T' {
		return 0, false
	}
	return dut.GetU16(buf[1:3]), true
}

func startPeerExtClock(rateHz uint32, maxFrames, timeoutMs uint16) bool {
	dut.DrainLink()
	dut.Cmd('E').U32(rateHz).U16(maxFrames).U16(timeoutMs)
	dut.Send()
	b, ok := dut.ReadLinkByte(300 * time.Millisecond)
	return ok && b == 'K'
}

func setPeerLoopback(enable bool) bool {
	dut.DrainLink()
	var on byte
	if enable {
		on = 1
	}
	dut.Cmd('L').Byte(on)
	dut.Send()
	b, ok := dut.ReadLinkByte(300 * time.Millisecond)
	return ok && b == 'K'
}

func peerMeasureMCK(windowMs uint16) (edges, elapsedUS uint32, ok bool) {
	dut.DrainLink()
	dut.Cmd('K').U16(windowMs)
	dut.Send()
	if b, ok := dut.ReadLinkByte(300 * time.Millisecond); !ok || b != 'K' {
		return 0, 0, false
	}
	var buf [9]byte
	if !dut.ReadLinkBytes(buf[:], time.Duration(windowMs)*time.Millisecond+500*time.Millisecond) || buf[0] != 'K' {
		return 0, 0, false
	}
	return dut.GetU32(buf[1:5]), dut.GetU32(buf[5:9]), true
}

func defaultTXConfig(freq uint32) machine.I2SConfig {
	return machine.I2SConfig{
		SCK:            sckPin,
		WS:             wsPin,
		SDO:            sdoPin,
		SDI:            machine.NoPin,
		Mode:           machine.I2SModeSource,
		Standard:       machine.I2StandardPhilips,
		ClockSource:    machine.I2SClockSourceInternal,
		DataFormat:     machine.I2SDataFormat16bit,
		AudioFrequency: freq,
		Stereo:         true,
	}
}

func runSuite(runDuplex, runMCLK bool) {
	var peerOK bool
	dut.RunGroup("ping", func() {
		peerOK = dut.PingPeer()
		if peerOK {
			dut.Pass("ping", "peer responded")
		} else {
			dut.Fail("ping", "no response from peer on control UART")
		}
	})
	if !peerOK {
		return
	}

	var clockOK bool
	dut.RunGroup("clock", func() {
		clockOK = testClock()
	})
	if clockOK {
		dut.RunGroup("rate", testRate)
		dut.RunGroup("data", testData)
		dut.RunGroup("mono", testMono)
		dut.RunGroup("order", testChannelOrder)
		dut.RunGroup("monoseq", testMonoSequence)
		dut.RunGroup("standard", testStandard)
		dut.RunGroup("format", testFormat)
		dut.RunGroup("stream", testStream)
		dut.RunGroup("retune", testRetune)
	} else {
		println("# skipping internal-clock TX groups because clock check failed")
	}
	dut.RunGroup("receive", testReceive)
	dut.RunGroup("extclock", testExtClock)
	dut.RunGroup("errors", func() {
		testErrors(clockOK)
	})
	if runDuplex {
		dut.RunGroup("duplex", testDuplex)
	}
	if runMCLK {
		dut.RunGroup("mclk", testMCLK)
	}
	i2sBus.Enable(false)
}

func testClock() bool {
	cfg := defaultTXConfig(16000)
	if err := i2sBus.Configure(cfg); err != nil {
		dut.Fail("clock-configure", "err="+dut.ErrText(err))
		return false
	}
	m := peerMeasure(50)
	if !m.ok {
		dut.Fail("clock-sck", "peer measure timeout")
		return false
	}
	if m.sckEdges > 0 {
		dut.Pass("clock-sck", "edges="+dut.Utoa(m.sckEdges))
	} else {
		dut.Fail("clock-sck", "edges=0")
	}
	if m.wsEdges > 0 {
		dut.Pass("clock-ws", "edges="+dut.Utoa(m.wsEdges))
	} else {
		dut.Fail("clock-ws", "edges=0")
	}
	if m.sckEdges == 0 || m.wsEdges == 0 {
		dut.Fail("clock-write", "skipped WriteStereo because clocks did not toggle")
		return false
	}

	var buf [32]uint32
	for i := range buf {
		buf[i] = 0xA5C35A3C
	}
	start := time.Now()
	n, err := i2sBus.WriteStereo(buf[:])
	elapsed := time.Since(start)
	if err == nil && n == len(buf) && elapsed < 2*time.Second {
		dut.Pass("clock-write", "n="+dut.Utoa(uint32(n))+" ms="+dut.Itoa64(elapsed.Milliseconds()))
		return true
	}
	dut.Fail("clock-write", "n="+dut.Utoa(uint32(n))+" err="+dut.ErrText(err)+" ms="+dut.Itoa64(elapsed.Milliseconds()))
	return false
}

func testRate() {
	freqs := [...]uint32{16000, 44100, 48000}
	for _, freq := range freqs {
		label := "rate-" + dut.Utoa(freq)
		if err := i2sBus.Configure(defaultTXConfig(freq)); err != nil {
			dut.Fail(label+"-ws", "configure err="+dut.ErrText(err))
			continue
		}
		m := peerMeasure(100)
		if !m.ok || m.elapsedUS == 0 {
			dut.Fail(label+"-ws", "peer measure failed")
			continue
		}
		wsHz := uint32(uint64(m.wsEdges) * 1_000_000 / uint64(m.elapsedUS))
		sckHz := uint32(uint64(m.sckEdges) * 1_000_000 / uint64(m.elapsedUS))
		wantSCK := wsHz * 32
		detail := "ws=" + dut.Utoa(wsHz) + "Hz want=" + dut.Utoa(freq) + "Hz"
		if withinPct(wsHz, freq, 3) {
			dut.Pass(label+"-ws", detail)
		} else {
			dut.Fail(label+"-ws", detail)
		}
		sckDetail := "sck=" + dut.Utoa(sckHz) + "Hz want=" + dut.Utoa(wantSCK) + "Hz slot=" + dut.Utoa(uint32(m.minSlot)) + ".." + dut.Utoa(uint32(m.maxSlot))
		if withinPct(sckHz, wantSCK, 3) && m.minSlot == 16 && m.maxSlot == 16 {
			dut.Pass(label+"-sck", sckDetail)
		} else {
			dut.Fail(label+"-sck", sckDetail)
		}
	}
}

func testData() {
	if err := i2sBus.Configure(defaultTXConfig(16000)); err != nil {
		dut.Fail("data-left", "configure err="+dut.ErrText(err))
		return
	}
	const wantL = uint32(0x5A3C)
	const wantR = uint32(0xA5C3)
	var buf [64]uint32
	for i := range buf {
		buf[i] = wantL | (wantR << 16)
	}
	if !startPeerCapture(captureFrames, 16, stdPhilips, 800) {
		dut.Fail("data-left", "peer arm failed")
		return
	}
	_, _ = i2sBus.WriteStereo(buf[:])
	_, _ = i2sBus.WriteStereo(buf[:])
	cap := readCaptureReply('C', 1200*time.Millisecond)
	if !cap.ok || cap.nonZero == 0 {
		dut.Fail("data-left", "got="+dut.Utoa(uint32(cap.got))+" nonzero="+dut.Utoa(uint32(cap.nonZero)))
		return
	}
	gotL := cap.frames[0][0]
	gotR := cap.frames[0][1]
	if gotL == wantL {
		dut.Pass("data-left", "got="+dut.Hex32(gotL))
	} else {
		dut.Fail("data-left", "got="+dut.Hex32(gotL)+" want="+dut.Hex32(wantL))
	}
	if gotR == wantR {
		dut.Pass("data-right", "got="+dut.Hex32(gotR))
	} else {
		dut.Fail("data-right", "got="+dut.Hex32(gotR)+" want="+dut.Hex32(wantR))
	}
}

func testMono() {
	cfg := defaultTXConfig(16000)
	cfg.Stereo = false
	if !configure("mono-16bit", cfg) {
	} else {
		const want = uint16(0x5A3C)
		var buf [64]uint16
		for i := range buf {
			buf[i] = want
		}
		if !startPeerCapture(captureFrames, 16, stdPhilips, 800) {
			dut.Fail("mono-16bit", "peer arm failed")
		} else {
			n, err := i2sBus.WriteMono(buf[:])
			_, _ = i2sBus.WriteMono(buf[:])
			cap := readCaptureReply('C', 1200*time.Millisecond)
			if err != nil || n != len(buf) {
				dut.Fail("mono-16bit", "n="+dut.Utoa(uint32(n))+" err="+dut.ErrText(err))
			} else if !cap.ok || cap.nonZero == 0 {
				dut.Fail("mono-16bit", "got="+dut.Utoa(uint32(cap.got))+" nonzero=0")
			} else if cap.frames[0][0] == uint32(want) {
				dut.Pass("mono-16bit", "left="+dut.Hex32(cap.frames[0][0])+" right="+dut.Hex32(cap.frames[0][1]))
			} else {
				dut.Fail("mono-16bit", "left="+dut.Hex32(cap.frames[0][0])+" right="+dut.Hex32(cap.frames[0][1])+" want="+dut.Hex32(uint32(want)))
			}
		}
	}

	cfg.DataFormat = machine.I2SDataFormat32bit
	if !configure("mono-32bit", cfg) {
		return
	}
	const want32 = uint32(0x12345678)
	var buf32 [64]uint32
	for i := range buf32 {
		buf32[i] = want32
	}
	if !startPeerCapture(captureFrames, 32, stdPhilips, 800) {
		dut.Fail("mono-32bit", "peer arm failed")
		return
	}
	_, _ = i2sBus.WriteStereo(buf32[:])
	_, _ = i2sBus.WriteStereo(buf32[:])
	cap := readCaptureReply('C', 1200*time.Millisecond)
	if !cap.ok || cap.nonZero == 0 {
		dut.Fail("mono-32bit", "got="+dut.Utoa(uint32(cap.got))+" nonzero=0")
	} else if cap.frames[0][0] == want32 {
		dut.Pass("mono-32bit", "left="+dut.Hex32(cap.frames[0][0])+" slot="+dut.Utoa(uint32(cap.minSlot)))
	} else {
		dut.Fail("mono-32bit", "left="+dut.Hex32(cap.frames[0][0])+" want="+dut.Hex32(want32)+" slot="+dut.Utoa(uint32(cap.minSlot)))
	}
}

func testChannelOrder() {
	const cycles = 8
	swapped := 0
	bad := 0
	for c := 0; c < cycles; c++ {
		if err := i2sBus.Configure(defaultTXConfig(16000)); err != nil {
			dut.Fail("order-stable", "configure err="+dut.ErrText(err))
			return
		}
		i2sBus.Enable(true)
		n := uint16(0x1234 + c*0x111)
		w := uint32(n) | (uint32(^n) << 16)
		var buf [64]uint32
		for i := range buf {
			buf[i] = w
		}
		if !startPeerCapture(captureFrames, 16, stdPhilips, 800) {
			dut.Fail("order-stable", "peer arm failed")
			return
		}
		_, _ = i2sBus.WriteStereo(buf[:])
		_, _ = i2sBus.WriteStereo(buf[:])
		cap := readCaptureReply('C', 1200*time.Millisecond)
		i2sBus.Enable(false)
		if !cap.ok || cap.nonZero == 0 {
			bad++
			continue
		}
		// Frame 0 can be partial if the first word lands in the right slot.
		l, r := cap.frames[1][0], cap.frames[1][1]
		if cap.frames[2] != cap.frames[1] || cap.frames[3] != cap.frames[1] {
			bad++
			continue
		}
		if l == uint32(n) && r == uint32(^n) {
			continue
		}
		if l == uint32(^n) && r == uint32(n) {
			swapped++
		} else {
			bad++
		}
	}
	detail := "cycles=" + dut.Utoa(cycles) + " swapped=" + dut.Utoa(uint32(swapped)) + " bad=" + dut.Utoa(uint32(bad))
	if swapped == 0 && bad == 0 {
		dut.Pass("order-stable", detail)
	} else {
		dut.Fail("order-stable", detail)
	}
}

func testMonoSequence() {
	cfg := defaultTXConfig(16000)
	cfg.Stereo = false
	if !configure("mono-sequence", cfg) {
		return
	}
	const base = uint16(0x1000)
	const chunk = 64
	if !startPeerStream(256, base, base, 1500) {
		dut.Fail("mono-sequence", "peer arm failed")
		return
	}
	var buf [chunk]uint16
	idx := uint16(0)
	for c := 0; c < 5; c++ {
		for i := range buf {
			buf[i] = base + idx
			idx++
		}
		_, _ = i2sBus.WriteMono(buf[:])
	}
	sr := readStreamReply(2000 * time.Millisecond)
	if !sr.ok {
		dut.Fail("mono-sequence", "peer stream reply timeout")
		return
	}
	detail := "matched=" + dut.Utoa(uint32(sr.matched)) + " drops=" + dut.Utoa(uint32(sr.drops)) + " repeats=" + dut.Utoa(uint32(sr.repeats)) + " split=" + dut.Utoa(uint32(sr.split))
	if sr.matched >= 200 && sr.drops == 0 && sr.repeats == 0 && sr.split == 0 {
		dut.Pass("mono-sequence", detail)
	} else {
		dut.Fail("mono-sequence", detail)
	}

	// Let the transmitter underrun between writes. Frames after the gap
	// must still carry the same sample on both slots.
	if !configure("mono-underrun", cfg) {
		return
	}
	if !startPeerStream(256, base, base, 1500) {
		dut.Fail("mono-underrun", "peer arm failed")
		return
	}
	idx = 0
	for c := 0; c < 6; c++ {
		for i := range buf {
			buf[i] = base + idx
			idx++
		}
		_, _ = i2sBus.WriteMono(buf[:])
		time.Sleep(20 * time.Millisecond)
	}
	sr = readStreamReply(2000 * time.Millisecond)
	if !sr.ok {
		dut.Fail("mono-underrun", "peer stream reply timeout")
		return
	}
	detail = "got=" + dut.Utoa(uint32(sr.got)) + " matched=" + dut.Utoa(uint32(sr.matched)) + " split=" + dut.Utoa(uint32(sr.split))
	if sr.matched > 0 && sr.split == 0 {
		dut.Pass("mono-underrun", detail)
	} else {
		dut.Fail("mono-underrun", detail)
	}
}

func testReceive() {
	const (
		rateHz = 16000
		baseL  = uint16(0x3000)
		baseR  = uint16(0x5000)
	)
	cfg := machine.I2SConfig{
		SCK:            sckPin,
		WS:             wsPin,
		SDO:            machine.NoPin,
		SDI:            sdoPin,
		Mode:           machine.I2SModeReceiver,
		Standard:       machine.I2StandardPhilips,
		ClockSource:    machine.I2SClockSourceExternal,
		DataFormat:     machine.I2SDataFormat16bit,
		AudioFrequency: rateHz,
		Stereo:         true,
	}
	if !configure("receive-stereo", cfg) {
	} else if !startPeerControllerTX(rateHz, 4096, baseL, baseR, 0) {
		dut.Fail("receive-stereo", "peer arm failed")
	} else {
		var buf [64]uint32
		n, err := i2sBus.ReadStereo(buf[:])
		_, _ = finishPeerControllerTX(1500 * time.Millisecond)
		if err != nil || n != len(buf) {
			dut.Fail("receive-stereo", "n="+dut.Utoa(uint32(n))+" err="+dut.ErrText(err))
		} else {
			matched := checkStereoSequence(buf[:], baseL, baseR)
			if matched >= 32 {
				dut.Pass("receive-stereo", "matched="+dut.Utoa(uint32(matched))+"/"+dut.Utoa(uint32(len(buf))))
			} else {
				dut.Fail("receive-stereo", "matched="+dut.Utoa(uint32(matched))+" first="+dut.Hex32(buf[0]))
			}
		}
	}

	cfg.Stereo = false
	if !configure("receive-mono", cfg) {
		return
	}
	if !startPeerControllerTX(rateHz, 4096, baseL, baseR, 0) {
		dut.Fail("receive-mono", "peer arm failed")
		return
	}
	var mbuf [64]uint16
	n, err := i2sBus.ReadMono(mbuf[:])
	_, _ = finishPeerControllerTX(1500 * time.Millisecond)
	if err != nil || n != len(mbuf) {
		dut.Fail("receive-mono", "n="+dut.Utoa(uint32(n))+" err="+dut.ErrText(err))
		return
	}
	matched := checkMonoSequence(mbuf[:], baseL)
	if matched >= 32 {
		dut.Pass("receive-mono", "matched="+dut.Utoa(uint32(matched))+"/"+dut.Utoa(uint32(len(mbuf))))
	} else {
		dut.Fail("receive-mono", "matched="+dut.Utoa(uint32(matched))+" samples="+dut.Hex32(uint32(mbuf[0]))+","+dut.Hex32(uint32(mbuf[1]))+","+dut.Hex32(uint32(mbuf[2]))+","+dut.Hex32(uint32(mbuf[3])))
	}
}

func checkStereoSequence(buf []uint32, baseL, baseR uint16) int {
	best := 0
	cur := 0
	var expect uint16
	locked := false
	for _, w := range buf {
		l := uint16(w & 0xFFFF)
		r := uint16(w >> 16)
		idxL := l - baseL
		idxR := r - baseR
		if idxL == idxR && idxL < 4096 {
			if locked && idxL == expect {
				cur++
			} else {
				cur = 1
				locked = true
			}
			expect = idxL + 1
			if cur > best {
				best = cur
			}
		} else {
			locked = false
			cur = 0
		}
	}
	return best
}

func checkMonoSequence(buf []uint16, baseL uint16) int {
	best := 0
	cur := 0
	var expect uint16
	locked := false
	for _, l := range buf {
		idx := l - baseL
		if idx < 4096 {
			if locked && idx == expect {
				cur++
			} else {
				cur = 1
				locked = true
			}
			expect = idx + 1
			if cur > best {
				best = cur
			}
		} else {
			locked = false
			cur = 0
		}
	}
	return best
}

func testExtClock() {
	const (
		rateHz = 16000
		wantL  = uint32(0x5A3C)
		wantR  = uint32(0xA5C3)
	)
	txCfg := defaultTXConfig(rateHz)
	txCfg.ClockSource = machine.I2SClockSourceExternal
	if !configure("extclock-tx", txCfg) {
	} else if !startPeerExtClock(rateHz, captureFrames, 1000) {
		dut.Fail("extclock-tx", "peer arm failed")
	} else {
		var buf [64]uint32
		for i := range buf {
			buf[i] = wantL | (wantR << 16)
		}
		_, _ = i2sBus.WriteStereo(buf[:])
		_, _ = i2sBus.WriteStereo(buf[:])
		cap := readCaptureReply('E', 1500*time.Millisecond)
		if !cap.ok || cap.nonZero == 0 {
			dut.Fail("extclock-tx", "got="+dut.Utoa(uint32(cap.got))+" nonzero=0")
		} else if cap.frames[0][0] == wantL && cap.frames[0][1] == wantR {
			dut.Pass("extclock-tx", "left="+dut.Hex32(cap.frames[0][0])+" right="+dut.Hex32(cap.frames[0][1]))
		} else {
			dut.Fail("extclock-tx", "left="+dut.Hex32(cap.frames[0][0])+" right="+dut.Hex32(cap.frames[0][1]))
		}
	}

	const (
		baseL = uint16(0x4000)
		baseR = uint16(0x6000)
	)
	rxCfg := machine.I2SConfig{
		SCK:            sckPin,
		WS:             wsPin,
		SDO:            machine.NoPin,
		SDI:            sdoPin,
		Mode:           machine.I2SModeReceiver,
		Standard:       machine.I2StandardPhilips,
		ClockSource:    machine.I2SClockSourceExternal,
		DataFormat:     machine.I2SDataFormat16bit,
		AudioFrequency: rateHz,
		Stereo:         true,
	}
	if !configure("extclock-rx", rxCfg) {
		return
	}
	if !startPeerControllerTX(rateHz, 4096, baseL, baseR, 0) {
		dut.Fail("extclock-rx", "peer arm failed")
		return
	}
	var buf [64]uint32
	n, err := i2sBus.ReadStereo(buf[:])
	_, _ = finishPeerControllerTX(1500 * time.Millisecond)
	if err != nil || n != len(buf) {
		dut.Fail("extclock-rx", "n="+dut.Utoa(uint32(n))+" err="+dut.ErrText(err))
		return
	}
	matched := checkStereoSequence(buf[:], baseL, baseR)
	if matched >= 32 {
		dut.Pass("extclock-rx", "matched="+dut.Utoa(uint32(matched))+"/"+dut.Utoa(uint32(len(buf))))
	} else {
		dut.Fail("extclock-rx", "matched="+dut.Utoa(uint32(matched))+" first="+dut.Hex32(buf[0]))
	}
}

func testStandard() {
	tests := [...]struct {
		name string
		std  machine.I2SStandard
		wire uint8
	}{
		{"standard-philips", machine.I2StandardPhilips, stdPhilips},
		{"standard-msb", machine.I2SStandardMSB, stdMSB},
		{"standard-lsb", machine.I2SStandardLSB, stdLSB},
	}
	const wantL = uint32(0x9249)
	const wantR = uint32(0xD553)
	var buf [64]uint32
	for i := range buf {
		buf[i] = wantL | (wantR << 16)
	}
	for _, tc := range tests {
		cfg := defaultTXConfig(16000)
		cfg.Standard = tc.std
		if !configure(tc.name, cfg) {
			continue
		}
		if !startPeerCapture(captureFrames, 16, tc.wire, 800) {
			dut.Fail(tc.name, "peer arm failed")
			continue
		}
		_, _ = i2sBus.WriteStereo(buf[:])
		_, _ = i2sBus.WriteStereo(buf[:])
		cap := readCaptureReply('C', 1200*time.Millisecond)
		if !cap.ok || cap.nonZero == 0 {
			dut.Fail(tc.name, "got="+dut.Utoa(uint32(cap.got))+" nonzero=0")
			continue
		}
		gotL, gotR := cap.frames[0][0], cap.frames[0][1]
		if gotL == wantL && gotR == wantR {
			dut.Pass(tc.name, "left="+dut.Hex32(gotL)+" right="+dut.Hex32(gotR))
		} else {
			dut.Fail(tc.name, "left="+dut.Hex32(gotL)+" right="+dut.Hex32(gotR)+" want="+dut.Hex32(wantL)+"/"+dut.Hex32(wantR))
		}
	}
}

func testFormat() {
	tests := [...]struct {
		name  string
		fmt   machine.I2SDataFormat
		bits  uint8
		wantL uint32
		wantR uint32
	}{
		{"format-8bit", machine.I2SDataFormat8bit, 8, 0x5A, 0xA5},
		{"format-16bit", machine.I2SDataFormat16bit, 16, 0x5A3C, 0xA5C3},
		{"format-24bit", machine.I2SDataFormat24bit, 24, 0x5A3C91, 0xA5C36E},
		{"format-32bit", machine.I2SDataFormat32bit, 32, 0x5A3C91E7, 0xA5C36E18},
	}
	for _, tc := range tests {
		cfg := defaultTXConfig(16000)
		cfg.DataFormat = tc.fmt
		if !configure(tc.name, cfg) {
			continue
		}
		if !startPeerCapture(captureFrames, tc.bits, stdPhilips, 800) {
			dut.Fail(tc.name, "peer arm failed")
			continue
		}
		var buf [64]uint32
		if tc.bits == 16 {
			for i := range buf {
				buf[i] = tc.wantL | (tc.wantR << 16)
			}
		} else {
			for i := 0; i < len(buf); i += 2 {
				buf[i] = tc.wantL
				buf[i+1] = tc.wantR
			}
		}
		_, _ = i2sBus.WriteStereo(buf[:])
		_, _ = i2sBus.WriteStereo(buf[:])
		cap := readCaptureReply('C', 1200*time.Millisecond)
		if !cap.ok || cap.nonZero == 0 {
			dut.Fail(tc.name, "got="+dut.Utoa(uint32(cap.got))+" nonzero=0")
			continue
		}
		gotL, gotR := cap.frames[0][0], cap.frames[0][1]
		detail := "slot=" + dut.Utoa(uint32(cap.minSlot)) + ".." + dut.Utoa(uint32(cap.maxSlot)) +
			" left=" + dut.Hex32(gotL) + " right=" + dut.Hex32(gotR)
		if cap.minSlot >= uint16(tc.bits) && gotL == tc.wantL && gotR == tc.wantR {
			dut.Pass(tc.name, detail)
		} else {
			dut.Fail(tc.name, detail+" want="+dut.Hex32(tc.wantL)+"/"+dut.Hex32(tc.wantR))
		}
	}
}

func testStream() {
	if err := i2sBus.Configure(defaultTXConfig(16000)); err != nil {
		dut.Fail("stream-continuity", "configure err="+dut.ErrText(err))
		return
	}
	const (
		baseL  = uint16(0x1000)
		baseR  = uint16(0x2000)
		chunk  = 64
		chunks = 5
	)
	if !startPeerStream(256, baseL, baseR, 1500) {
		dut.Fail("stream-continuity", "peer arm failed")
		return
	}
	var buf [chunk]uint32
	idx := uint16(0)
	for c := 0; c < chunks; c++ {
		for i := 0; i < chunk; i++ {
			buf[i] = uint32(baseL+idx) | (uint32(baseR+idx) << 16)
			idx++
		}
		_, _ = i2sBus.WriteStereo(buf[:])
	}
	sr := readStreamReply(2000 * time.Millisecond)
	if !sr.ok {
		dut.Fail("stream-continuity", "peer stream reply timeout")
		return
	}
	detail := "matched=" + dut.Utoa(uint32(sr.matched)) + " drops=" + dut.Utoa(uint32(sr.drops)) + " repeats=" + dut.Utoa(uint32(sr.repeats))
	if sr.matched >= 200 && sr.drops == 0 && sr.repeats == 0 {
		dut.Pass("stream-continuity", detail)
	} else {
		dut.Fail("stream-continuity", detail)
	}
	// At 16 kHz, WS period is 62.5 us; allow up to 250 us for jitter.
	gapDetail := "maxWsGap=" + dut.Utoa(sr.maxWsGapUS) + "us"
	if sr.maxWsGapUS > 0 && sr.maxWsGapUS <= 250 {
		dut.Pass("stream-nogap", gapDetail)
	} else {
		dut.Fail("stream-nogap", gapDetail)
	}
}

func testRetune() {
	if err := i2sBus.Configure(defaultTXConfig(16000)); err != nil {
		dut.Fail("retune-setfreq", "configure err="+dut.ErrText(err))
		return
	}
	if err := i2sBus.SetSampleFrequency(32000); err != nil {
		dut.Fail("retune-setfreq", "SetSampleFrequency(32000) err="+dut.ErrText(err))
	} else {
		m := peerMeasure(100)
		if !m.ok || m.elapsedUS == 0 {
			dut.Fail("retune-setfreq", "peer measure failed")
		} else {
			wsHz := uint32(uint64(m.wsEdges) * 1_000_000 / uint64(m.elapsedUS))
			if withinPct(wsHz, 32000, 3) {
				dut.Pass("retune-setfreq", "ws="+dut.Utoa(wsHz)+"Hz")
			} else {
				dut.Fail("retune-setfreq", "ws="+dut.Utoa(wsHz)+"Hz want=32000Hz")
			}
		}
	}

	i2sBus.Enable(false)
	time.Sleep(10 * time.Millisecond)
	mOff := peerMeasure(50)
	if mOff.ok && mOff.sckEdges == 0 && mOff.wsEdges == 0 {
		dut.Pass("retune-disable", "sck=0 ws=0")
	} else {
		dut.Fail("retune-disable", "sck="+dut.Utoa(mOff.sckEdges)+" ws="+dut.Utoa(mOff.wsEdges))
	}

	i2sBus.Enable(true)
	time.Sleep(10 * time.Millisecond)
	mOn := peerMeasure(50)
	if mOn.ok && mOn.sckEdges > 0 && mOn.wsEdges > 0 {
		dut.Pass("retune-reenable", "sck="+dut.Utoa(mOn.sckEdges)+" ws="+dut.Utoa(mOn.wsEdges))
	} else {
		dut.Fail("retune-reenable", "sck="+dut.Utoa(mOn.sckEdges)+" ws="+dut.Utoa(mOn.wsEdges))
	}
}

func testErrors(clockOK bool) {
	err := i2sBus.SetSampleFrequency(0)
	if err == machine.ErrInvalidSampleFrequency {
		dut.Pass("errors-freq-zero", "err="+dut.ErrText(err))
	} else {
		dut.Fail("errors-freq-zero", "got="+dut.ErrText(err)+" want=ErrInvalidSampleFrequency")
	}

	if !clockOK {
		dut.Fail("errors-write-len", "skipped because clocks did not toggle")
		return
	}
	if err := i2sBus.Configure(defaultTXConfig(16000)); err != nil {
		dut.Fail("errors-write-len", "configure err="+dut.ErrText(err))
		return
	}
	var buf [16]uint32
	for i := range buf {
		buf[i] = 0x5A3CA5C3
	}
	n, err := i2sBus.WriteStereo(buf[:])
	if err == nil && n == len(buf) {
		dut.Pass("errors-write-len", "n="+dut.Utoa(uint32(n)))
	} else {
		dut.Fail("errors-write-len", "n="+dut.Utoa(uint32(n))+" err="+dut.ErrText(err))
	}
}

func testDuplex() {
	if sdiPin == sdoPin {
		dut.Skip("duplex-loopback", "board has no separate SDI pin")
		return
	}
	if !setPeerLoopback(true) {
		dut.Fail("duplex-loopback", "peer loopback enable failed")
		return
	}
	defer setPeerLoopback(false)

	cfg := defaultTXConfig(16000)
	cfg.SDI = sdiPin
	cfg.Mode = machine.I2SModeSourceReceiver
	if !configure("duplex-loopback", cfg) {
		return
	}

	const (
		baseL = uint16(0x2000)
		baseR = uint16(0x7000)
	)
	var tx [64]uint32
	for i := range tx {
		tx[i] = uint32(baseL+uint16(i)) | (uint32(baseR+uint16(i)) << 16)
	}
	done := make(chan struct{})
	go func() {
		for k := 0; k < 10; k++ {
			_, _ = i2sBus.WriteStereo(tx[:])
		}
		close(done)
	}()

	var rx [64]uint32
	var best int
	var first uint32
	var readErr error
	var readN int
	for k := 0; k < 10; k++ {
		readN, readErr = i2sBus.ReadStereo(rx[:])
		if readErr != nil || readN != len(rx) {
			break
		}
		if m := checkStereoSequence(rx[:], baseL, baseR); m > best {
			best = m
		}
		if first == 0 {
			first = rx[0]
		}
		if best >= 16 {
			break
		}
	}
	<-done
	if readErr != nil || readN != len(rx) {
		dut.Fail("duplex-loopback", "n="+dut.Utoa(uint32(readN))+" err="+dut.ErrText(readErr))
		return
	}
	if best >= 16 {
		dut.Pass("duplex-loopback", "matched="+dut.Utoa(uint32(best))+"/"+dut.Utoa(uint32(len(rx))))
	} else {
		dut.Fail("duplex-loopback", "matched="+dut.Utoa(uint32(best))+" first="+dut.Hex32(first))
	}
}

func testMCLK() {
	cfg := defaultTXConfig(16000)
	cfg.MainClockOutput = true
	if !configure("mclk-rate", cfg) {
		return
	}
	edges, elapsedUS, ok := peerMeasureMCK(50)
	if !ok || elapsedUS == 0 {
		dut.Fail("mclk-rate", "peer measure failed")
		return
	}
	mckHz := uint32(uint64(edges) * 1_000_000 / uint64(elapsedUS))
	mult := (mckHz + 8000) / 16000
	validMult := mult == 128 || mult == 256 || mult == 384 || mult == 512
	detail := "mck=" + dut.Utoa(mckHz) + "Hz mult=" + dut.Utoa(mult) + "x"
	if validMult && withinPct(mckHz, mult*16000, 3) {
		dut.Pass("mclk-rate", detail)
	} else {
		dut.Fail("mclk-rate", detail)
	}
}
