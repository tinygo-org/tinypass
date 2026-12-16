//go:build tinygo

// DUT firmware for the I2S hardware test. Runs controller and target tests
// against an RP2040 Raspberry Pi Pico peer running PIO0.
package main

import (
	"machine"
	"time"
)

const (
	ctrlBaud  = 115200
	hexDigits = "0123456789abcdef"

	stdPhilips = 0
	stdMSB     = 1
	stdLSB     = 2
)

func utoa(v uint32) string {
	if v == 0 {
		return "0"
	}
	var buf [10]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

func itoa64(v int64) string {
	if v < 0 {
		return "-" + utoa(uint32(-v))
	}
	return utoa(uint32(v))
}

func hex32(v uint32) string {
	var buf [8]byte
	for i := 7; i >= 0; i-- {
		buf[i] = hexDigits[v&0xF]
		v >>= 4
	}
	return "0x" + string(buf[:])
}

func errText(err error) string {
	if err == nil {
		return "nil"
	}
	return err.Error()
}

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
	link.Configure(machine.UARTConfig{BaudRate: ctrlBaud})

	for {
		cmd := waitStart()
		runDuplex := cmd == 'd' || cmd == 'a'
		runMCLK := cmd == 'm' || cmd == 'a'
		runSuite(runDuplex, runMCLK)
		drainSerial()
		println("DONE")
	}
}

// drainSerial drops command bytes the host resent while a run was going.
func drainSerial() {
	for {
		if _, err := machine.Serial.ReadByte(); err != nil {
			return
		}
	}
}

func waitStart() byte {
	next := time.Now()
	for {
		if b, err := machine.Serial.ReadByte(); err == nil {
			if b == 'g' || b == 'd' || b == 'm' || b == 'a' {
				return b
			}
		}
		if !time.Now().Before(next) {
			println("READY")
			next = time.Now().Add(time.Second)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func drainLink() {
	for link.Buffered() > 0 {
		link.ReadByte()
	}
}

func readLinkByte(timeout time.Duration) (byte, bool) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if b, err := link.ReadByte(); err == nil {
			return b, true
		}
	}
	return 0, false
}

func readLinkBytes(buf []byte, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for i := range buf {
		for {
			if b, err := link.ReadByte(); err == nil {
				buf[i] = b
				break
			}
			if !time.Now().Before(deadline) {
				return false
			}
		}
	}
	return true
}

func getU16(b []byte) uint16 {
	return uint16(b[0]) | uint16(b[1])<<8
}

func getU32(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

func putU16(v uint16) {
	link.WriteByte(byte(v))
	link.WriteByte(byte(v >> 8))
}

func putU32(v uint32) {
	link.WriteByte(byte(v))
	link.WriteByte(byte(v >> 8))
	link.WriteByte(byte(v >> 16))
	link.WriteByte(byte(v >> 24))
}

func pingPeer() bool {
	for attempt := 0; attempt < 5; attempt++ {
		drainLink()
		link.WriteByte('P')
		if b, ok := readLinkByte(200 * time.Millisecond); ok && b == 'K' {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func runGroup(name string, fn func()) {
	println("RUN " + name)
	start := time.Now()
	fn()
	println("END " + name + " " + itoa64(time.Since(start).Milliseconds()) + "ms")
}

func pass(name, detail string) {
	println("PASS " + name + " " + detail)
}

func fail(name, detail string) {
	println("FAIL " + name + " " + detail)
}

func skip(name, detail string) {
	println("SKIP " + name + " " + detail)
}

// Text of errI2SUnsupported in machine_esp32xx_i2s.go and machine_nrf52xxx_i2s.go.
const errUnsupportedText = "i2s: unsupported configuration"

func configure(name string, cfg machine.I2SConfig) bool {
	err := i2sBus.Configure(cfg)
	if err == nil {
		return true
	}
	if err.Error() == errUnsupportedText {
		skip(name, "unsupported by driver")
	} else {
		fail(name, "configure err="+errText(err))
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
	drainLink()
	link.WriteByte('M')
	putU16(windowMs)
	if b, ok := readLinkByte(300 * time.Millisecond); !ok || b != 'K' {
		return r
	}
	var buf [21]byte
	if !readLinkBytes(buf[:], time.Duration(windowMs)*time.Millisecond+500*time.Millisecond) || buf[0] != 'M' {
		return r
	}
	r.sckEdges = getU32(buf[1:5])
	r.wsEdges = getU32(buf[5:9])
	r.elapsedUS = getU32(buf[9:13])
	r.minSlot = getU16(buf[13:15])
	r.maxSlot = getU16(buf[15:17])
	r.maxWsGapUS = getU32(buf[17:21])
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
	if !readLinkBytes(buf[:], timeout) || buf[0] != tag {
		return r
	}
	r.got = getU16(buf[1:3])
	r.nonZero = getU16(buf[3:5])
	off := 5
	for i := 0; i < 4; i++ {
		r.frames[i][0] = getU32(buf[off : off+4])
		r.frames[i][1] = getU32(buf[off+4 : off+8])
		off += 8
	}
	r.minSlot = getU16(buf[37:39])
	r.maxSlot = getU16(buf[39:41])
	r.maxWsGapUS = getU32(buf[41:45])
	r.ok = true
	return r
}

func startPeerCapture(maxFrames uint16, dataBits, std uint8, timeoutMs uint16) bool {
	drainLink()
	link.WriteByte('C')
	putU16(maxFrames)
	link.WriteByte(dataBits)
	link.WriteByte(std)
	putU16(timeoutMs)
	b, ok := readLinkByte(300 * time.Millisecond)
	return ok && b == 'K'
}

func startPeerStream(frames, baseL, baseR, timeoutMs uint16) bool {
	drainLink()
	link.WriteByte('S')
	putU16(frames)
	putU16(baseL)
	putU16(baseR)
	putU16(timeoutMs)
	b, ok := readLinkByte(300 * time.Millisecond)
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
	if !readLinkBytes(buf[:], timeout) || buf[0] != 'S' {
		return r
	}
	r.got = getU16(buf[1:3])
	r.matched = getU16(buf[3:5])
	r.drops = getU16(buf[5:7])
	r.repeats = getU16(buf[7:9])
	r.maxWsGapUS = getU32(buf[9:13])
	r.split = getU16(buf[13:15])
	r.ok = true
	return r
}

func startPeerControllerTX(rateHz uint32, frames, baseL, baseR uint16, pinSel uint8) bool {
	drainLink()
	link.WriteByte('T')
	putU32(rateHz)
	putU16(frames)
	putU16(baseL)
	putU16(baseR)
	link.WriteByte(pinSel)
	b, ok := readLinkByte(300 * time.Millisecond)
	return ok && b == 'K'
}

func finishPeerControllerTX(timeout time.Duration) (uint16, bool) {
	var buf [3]byte
	if !readLinkBytes(buf[:], timeout) || buf[0] != 'T' {
		return 0, false
	}
	return getU16(buf[1:3]), true
}

func startPeerExtClock(rateHz uint32, maxFrames, timeoutMs uint16) bool {
	drainLink()
	link.WriteByte('E')
	putU32(rateHz)
	putU16(maxFrames)
	putU16(timeoutMs)
	b, ok := readLinkByte(300 * time.Millisecond)
	return ok && b == 'K'
}

func setPeerLoopback(enable bool) bool {
	drainLink()
	link.WriteByte('L')
	if enable {
		link.WriteByte(1)
	} else {
		link.WriteByte(0)
	}
	b, ok := readLinkByte(300 * time.Millisecond)
	return ok && b == 'K'
}

func peerMeasureMCK(windowMs uint16) (edges, elapsedUS uint32, ok bool) {
	drainLink()
	link.WriteByte('K')
	putU16(windowMs)
	if b, ok := readLinkByte(300 * time.Millisecond); !ok || b != 'K' {
		return 0, 0, false
	}
	var buf [9]byte
	if !readLinkBytes(buf[:], time.Duration(windowMs)*time.Millisecond+500*time.Millisecond) || buf[0] != 'K' {
		return 0, 0, false
	}
	return getU32(buf[1:5]), getU32(buf[5:9]), true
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
	runGroup("ping", func() {
		peerOK = pingPeer()
		if peerOK {
			pass("ping", "peer responded")
		} else {
			fail("ping", "no response from peer on control UART")
		}
	})
	if !peerOK {
		return
	}

	var clockOK bool
	runGroup("clock", func() {
		clockOK = testClock()
	})
	if clockOK {
		runGroup("rate", testRate)
		runGroup("data", testData)
		runGroup("mono", testMono)
		runGroup("order", testChannelOrder)
		runGroup("monoseq", testMonoSequence)
		runGroup("standard", testStandard)
		runGroup("format", testFormat)
		runGroup("stream", testStream)
		runGroup("retune", testRetune)
	} else {
		println("# skipping internal-clock TX groups because clock check failed")
	}
	runGroup("receive", testReceive)
	runGroup("extclock", testExtClock)
	runGroup("errors", func() {
		testErrors(clockOK)
	})
	if runDuplex {
		runGroup("duplex", testDuplex)
	}
	if runMCLK {
		runGroup("mclk", testMCLK)
	}
	i2sBus.Enable(false)
}

func testClock() bool {
	cfg := defaultTXConfig(16000)
	if err := i2sBus.Configure(cfg); err != nil {
		fail("clock-configure", "err="+errText(err))
		return false
	}
	m := peerMeasure(50)
	if !m.ok {
		fail("clock-sck", "peer measure timeout")
		return false
	}
	if m.sckEdges > 0 {
		pass("clock-sck", "edges="+utoa(m.sckEdges))
	} else {
		fail("clock-sck", "edges=0")
	}
	if m.wsEdges > 0 {
		pass("clock-ws", "edges="+utoa(m.wsEdges))
	} else {
		fail("clock-ws", "edges=0")
	}
	if m.sckEdges == 0 || m.wsEdges == 0 {
		fail("clock-write", "skipped WriteStereo because clocks did not toggle")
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
		pass("clock-write", "n="+utoa(uint32(n))+" ms="+itoa64(elapsed.Milliseconds()))
		return true
	}
	fail("clock-write", "n="+utoa(uint32(n))+" err="+errText(err)+" ms="+itoa64(elapsed.Milliseconds()))
	return false
}

func testRate() {
	freqs := [...]uint32{16000, 44100, 48000}
	for _, freq := range freqs {
		label := "rate-" + utoa(freq)
		if err := i2sBus.Configure(defaultTXConfig(freq)); err != nil {
			fail(label+"-ws", "configure err="+errText(err))
			continue
		}
		m := peerMeasure(100)
		if !m.ok || m.elapsedUS == 0 {
			fail(label+"-ws", "peer measure failed")
			continue
		}
		wsHz := uint32(uint64(m.wsEdges) * 1_000_000 / uint64(m.elapsedUS))
		sckHz := uint32(uint64(m.sckEdges) * 1_000_000 / uint64(m.elapsedUS))
		wantSCK := wsHz * 32
		detail := "ws=" + utoa(wsHz) + "Hz want=" + utoa(freq) + "Hz"
		if withinPct(wsHz, freq, 3) {
			pass(label+"-ws", detail)
		} else {
			fail(label+"-ws", detail)
		}
		sckDetail := "sck=" + utoa(sckHz) + "Hz want=" + utoa(wantSCK) + "Hz slot=" + utoa(uint32(m.minSlot)) + ".." + utoa(uint32(m.maxSlot))
		if withinPct(sckHz, wantSCK, 3) && m.minSlot == 16 && m.maxSlot == 16 {
			pass(label+"-sck", sckDetail)
		} else {
			fail(label+"-sck", sckDetail)
		}
	}
}

func testData() {
	if err := i2sBus.Configure(defaultTXConfig(16000)); err != nil {
		fail("data-left", "configure err="+errText(err))
		return
	}
	const wantL = uint32(0x5A3C)
	const wantR = uint32(0xA5C3)
	var buf [64]uint32
	for i := range buf {
		buf[i] = wantL | (wantR << 16)
	}
	if !startPeerCapture(256, 16, stdPhilips, 800) {
		fail("data-left", "peer arm failed")
		return
	}
	_, _ = i2sBus.WriteStereo(buf[:])
	_, _ = i2sBus.WriteStereo(buf[:])
	cap := readCaptureReply('C', 1200*time.Millisecond)
	if !cap.ok || cap.nonZero == 0 {
		fail("data-left", "got="+utoa(uint32(cap.got))+" nonzero="+utoa(uint32(cap.nonZero)))
		return
	}
	gotL := cap.frames[0][0]
	gotR := cap.frames[0][1]
	if gotL == wantL {
		pass("data-left", "got="+hex32(gotL))
	} else {
		fail("data-left", "got="+hex32(gotL)+" want="+hex32(wantL))
	}
	if gotR == wantR {
		pass("data-right", "got="+hex32(gotR))
	} else {
		fail("data-right", "got="+hex32(gotR)+" want="+hex32(wantR))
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
		if !startPeerCapture(256, 16, stdPhilips, 800) {
			fail("mono-16bit", "peer arm failed")
		} else {
			n, err := i2sBus.WriteMono(buf[:])
			_, _ = i2sBus.WriteMono(buf[:])
			cap := readCaptureReply('C', 1200*time.Millisecond)
			if err != nil || n != len(buf) {
				fail("mono-16bit", "n="+utoa(uint32(n))+" err="+errText(err))
			} else if !cap.ok || cap.nonZero == 0 {
				fail("mono-16bit", "got="+utoa(uint32(cap.got))+" nonzero=0")
			} else if cap.frames[0][0] == uint32(want) {
				pass("mono-16bit", "left="+hex32(cap.frames[0][0])+" right="+hex32(cap.frames[0][1]))
			} else {
				fail("mono-16bit", "left="+hex32(cap.frames[0][0])+" right="+hex32(cap.frames[0][1])+" want="+hex32(uint32(want)))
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
	if !startPeerCapture(256, 32, stdPhilips, 800) {
		fail("mono-32bit", "peer arm failed")
		return
	}
	_, _ = i2sBus.WriteStereo(buf32[:])
	_, _ = i2sBus.WriteStereo(buf32[:])
	cap := readCaptureReply('C', 1200*time.Millisecond)
	if !cap.ok || cap.nonZero == 0 {
		fail("mono-32bit", "got="+utoa(uint32(cap.got))+" nonzero=0")
	} else if cap.frames[0][0] == want32 {
		pass("mono-32bit", "left="+hex32(cap.frames[0][0])+" slot="+utoa(uint32(cap.minSlot)))
	} else {
		fail("mono-32bit", "left="+hex32(cap.frames[0][0])+" want="+hex32(want32)+" slot="+utoa(uint32(cap.minSlot)))
	}
}

func testChannelOrder() {
	const cycles = 8
	swapped := 0
	bad := 0
	for c := 0; c < cycles; c++ {
		if err := i2sBus.Configure(defaultTXConfig(16000)); err != nil {
			fail("order-stable", "configure err="+errText(err))
			return
		}
		i2sBus.Enable(true)
		n := uint16(0x1234 + c*0x111)
		w := uint32(n) | (uint32(^n) << 16)
		var buf [64]uint32
		for i := range buf {
			buf[i] = w
		}
		if !startPeerCapture(256, 16, stdPhilips, 800) {
			fail("order-stable", "peer arm failed")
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
	detail := "cycles=" + utoa(cycles) + " swapped=" + utoa(uint32(swapped)) + " bad=" + utoa(uint32(bad))
	if swapped == 0 && bad == 0 {
		pass("order-stable", detail)
	} else {
		fail("order-stable", detail)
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
		fail("mono-sequence", "peer arm failed")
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
		fail("mono-sequence", "peer stream reply timeout")
		return
	}
	detail := "matched=" + utoa(uint32(sr.matched)) + " drops=" + utoa(uint32(sr.drops)) + " repeats=" + utoa(uint32(sr.repeats)) + " split=" + utoa(uint32(sr.split))
	if sr.matched >= 200 && sr.drops == 0 && sr.repeats == 0 && sr.split == 0 {
		pass("mono-sequence", detail)
	} else {
		fail("mono-sequence", detail)
	}

	// Let the transmitter underrun between writes. Frames after the gap
	// must still carry the same sample on both slots.
	if !configure("mono-underrun", cfg) {
		return
	}
	if !startPeerStream(256, base, base, 1500) {
		fail("mono-underrun", "peer arm failed")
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
		fail("mono-underrun", "peer stream reply timeout")
		return
	}
	detail = "got=" + utoa(uint32(sr.got)) + " matched=" + utoa(uint32(sr.matched)) + " split=" + utoa(uint32(sr.split))
	if sr.matched > 0 && sr.split == 0 {
		pass("mono-underrun", detail)
	} else {
		fail("mono-underrun", detail)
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
		fail("receive-stereo", "peer arm failed")
	} else {
		var buf [64]uint32
		n, err := i2sBus.ReadStereo(buf[:])
		_, _ = finishPeerControllerTX(1500 * time.Millisecond)
		if err != nil || n != len(buf) {
			fail("receive-stereo", "n="+utoa(uint32(n))+" err="+errText(err))
		} else {
			matched := checkStereoSequence(buf[:], baseL, baseR)
			if matched >= 32 {
				pass("receive-stereo", "matched="+utoa(uint32(matched))+"/"+utoa(uint32(len(buf))))
			} else {
				fail("receive-stereo", "matched="+utoa(uint32(matched))+" first="+hex32(buf[0]))
			}
		}
	}

	cfg.Stereo = false
	if !configure("receive-mono", cfg) {
		return
	}
	if !startPeerControllerTX(rateHz, 4096, baseL, baseR, 0) {
		fail("receive-mono", "peer arm failed")
		return
	}
	var mbuf [64]uint16
	n, err := i2sBus.ReadMono(mbuf[:])
	_, _ = finishPeerControllerTX(1500 * time.Millisecond)
	if err != nil || n != len(mbuf) {
		fail("receive-mono", "n="+utoa(uint32(n))+" err="+errText(err))
		return
	}
	matched := checkMonoSequence(mbuf[:], baseL)
	if matched >= 32 {
		pass("receive-mono", "matched="+utoa(uint32(matched))+"/"+utoa(uint32(len(mbuf))))
	} else {
		fail("receive-mono", "matched="+utoa(uint32(matched))+" samples="+hex32(uint32(mbuf[0]))+","+hex32(uint32(mbuf[1]))+","+hex32(uint32(mbuf[2]))+","+hex32(uint32(mbuf[3])))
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
	} else if !startPeerExtClock(rateHz, 256, 1000) {
		fail("extclock-tx", "peer arm failed")
	} else {
		var buf [64]uint32
		for i := range buf {
			buf[i] = wantL | (wantR << 16)
		}
		_, _ = i2sBus.WriteStereo(buf[:])
		_, _ = i2sBus.WriteStereo(buf[:])
		cap := readCaptureReply('E', 1500*time.Millisecond)
		if !cap.ok || cap.nonZero == 0 {
			fail("extclock-tx", "got="+utoa(uint32(cap.got))+" nonzero=0")
		} else if cap.frames[0][0] == wantL && cap.frames[0][1] == wantR {
			pass("extclock-tx", "left="+hex32(cap.frames[0][0])+" right="+hex32(cap.frames[0][1]))
		} else {
			fail("extclock-tx", "left="+hex32(cap.frames[0][0])+" right="+hex32(cap.frames[0][1]))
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
		fail("extclock-rx", "peer arm failed")
		return
	}
	var buf [64]uint32
	n, err := i2sBus.ReadStereo(buf[:])
	_, _ = finishPeerControllerTX(1500 * time.Millisecond)
	if err != nil || n != len(buf) {
		fail("extclock-rx", "n="+utoa(uint32(n))+" err="+errText(err))
		return
	}
	matched := checkStereoSequence(buf[:], baseL, baseR)
	if matched >= 32 {
		pass("extclock-rx", "matched="+utoa(uint32(matched))+"/"+utoa(uint32(len(buf))))
	} else {
		fail("extclock-rx", "matched="+utoa(uint32(matched))+" first="+hex32(buf[0]))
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
		if !startPeerCapture(256, 16, tc.wire, 800) {
			fail(tc.name, "peer arm failed")
			continue
		}
		_, _ = i2sBus.WriteStereo(buf[:])
		_, _ = i2sBus.WriteStereo(buf[:])
		cap := readCaptureReply('C', 1200*time.Millisecond)
		if !cap.ok || cap.nonZero == 0 {
			fail(tc.name, "got="+utoa(uint32(cap.got))+" nonzero=0")
			continue
		}
		gotL, gotR := cap.frames[0][0], cap.frames[0][1]
		if gotL == wantL && gotR == wantR {
			pass(tc.name, "left="+hex32(gotL)+" right="+hex32(gotR))
		} else {
			fail(tc.name, "left="+hex32(gotL)+" right="+hex32(gotR)+" want="+hex32(wantL)+"/"+hex32(wantR))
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
		if !startPeerCapture(256, tc.bits, stdPhilips, 800) {
			fail(tc.name, "peer arm failed")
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
			fail(tc.name, "got="+utoa(uint32(cap.got))+" nonzero=0")
			continue
		}
		gotL, gotR := cap.frames[0][0], cap.frames[0][1]
		detail := "slot=" + utoa(uint32(cap.minSlot)) + ".." + utoa(uint32(cap.maxSlot)) +
			" left=" + hex32(gotL) + " right=" + hex32(gotR)
		if cap.minSlot >= uint16(tc.bits) && gotL == tc.wantL && gotR == tc.wantR {
			pass(tc.name, detail)
		} else {
			fail(tc.name, detail+" want="+hex32(tc.wantL)+"/"+hex32(tc.wantR))
		}
	}
}

func testStream() {
	if err := i2sBus.Configure(defaultTXConfig(16000)); err != nil {
		fail("stream-continuity", "configure err="+errText(err))
		return
	}
	const (
		baseL  = uint16(0x1000)
		baseR  = uint16(0x2000)
		chunk  = 64
		chunks = 5
	)
	if !startPeerStream(256, baseL, baseR, 1500) {
		fail("stream-continuity", "peer arm failed")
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
		fail("stream-continuity", "peer stream reply timeout")
		return
	}
	detail := "matched=" + utoa(uint32(sr.matched)) + " drops=" + utoa(uint32(sr.drops)) + " repeats=" + utoa(uint32(sr.repeats))
	if sr.matched >= 200 && sr.drops == 0 && sr.repeats == 0 {
		pass("stream-continuity", detail)
	} else {
		fail("stream-continuity", detail)
	}
	// At 16 kHz, WS period is 62.5 us; allow up to 250 us for jitter.
	gapDetail := "maxWsGap=" + utoa(sr.maxWsGapUS) + "us"
	if sr.maxWsGapUS > 0 && sr.maxWsGapUS <= 250 {
		pass("stream-nogap", gapDetail)
	} else {
		fail("stream-nogap", gapDetail)
	}
}

func testRetune() {
	if err := i2sBus.Configure(defaultTXConfig(16000)); err != nil {
		fail("retune-setfreq", "configure err="+errText(err))
		return
	}
	if err := i2sBus.SetSampleFrequency(32000); err != nil {
		fail("retune-setfreq", "SetSampleFrequency(32000) err="+errText(err))
	} else {
		m := peerMeasure(100)
		if !m.ok || m.elapsedUS == 0 {
			fail("retune-setfreq", "peer measure failed")
		} else {
			wsHz := uint32(uint64(m.wsEdges) * 1_000_000 / uint64(m.elapsedUS))
			if withinPct(wsHz, 32000, 3) {
				pass("retune-setfreq", "ws="+utoa(wsHz)+"Hz")
			} else {
				fail("retune-setfreq", "ws="+utoa(wsHz)+"Hz want=32000Hz")
			}
		}
	}

	i2sBus.Enable(false)
	time.Sleep(10 * time.Millisecond)
	mOff := peerMeasure(50)
	if mOff.ok && mOff.sckEdges == 0 && mOff.wsEdges == 0 {
		pass("retune-disable", "sck=0 ws=0")
	} else {
		fail("retune-disable", "sck="+utoa(mOff.sckEdges)+" ws="+utoa(mOff.wsEdges))
	}

	i2sBus.Enable(true)
	time.Sleep(10 * time.Millisecond)
	mOn := peerMeasure(50)
	if mOn.ok && mOn.sckEdges > 0 && mOn.wsEdges > 0 {
		pass("retune-reenable", "sck="+utoa(mOn.sckEdges)+" ws="+utoa(mOn.wsEdges))
	} else {
		fail("retune-reenable", "sck="+utoa(mOn.sckEdges)+" ws="+utoa(mOn.wsEdges))
	}
}

func testErrors(clockOK bool) {
	err := i2sBus.SetSampleFrequency(0)
	if err == machine.ErrInvalidSampleFrequency {
		pass("errors-freq-zero", "err="+errText(err))
	} else {
		fail("errors-freq-zero", "got="+errText(err)+" want=ErrInvalidSampleFrequency")
	}

	if !clockOK {
		fail("errors-write-len", "skipped because clocks did not toggle")
		return
	}
	if err := i2sBus.Configure(defaultTXConfig(16000)); err != nil {
		fail("errors-write-len", "configure err="+errText(err))
		return
	}
	var buf [16]uint32
	for i := range buf {
		buf[i] = 0x5A3CA5C3
	}
	n, err := i2sBus.WriteStereo(buf[:])
	if err == nil && n == len(buf) {
		pass("errors-write-len", "n="+utoa(uint32(n)))
	} else {
		fail("errors-write-len", "n="+utoa(uint32(n))+" err="+errText(err))
	}
}

func testDuplex() {
	if sdiPin == sdoPin {
		skip("duplex-loopback", "board has no separate SDI pin")
		return
	}
	if !setPeerLoopback(true) {
		fail("duplex-loopback", "peer loopback enable failed")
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
		for k := 0; k < 4; k++ {
			_, _ = i2sBus.WriteStereo(tx[:])
		}
		close(done)
	}()

	var rx [64]uint32
	n, err := i2sBus.ReadStereo(rx[:])
	<-done
	if err != nil || n != len(rx) {
		fail("duplex-loopback", "n="+utoa(uint32(n))+" err="+errText(err))
		return
	}
	matched := checkStereoSequence(rx[:], baseL, baseR)
	if matched >= 16 {
		pass("duplex-loopback", "matched="+utoa(uint32(matched))+"/"+utoa(uint32(len(rx))))
	} else {
		fail("duplex-loopback", "matched="+utoa(uint32(matched))+" first="+hex32(rx[0]))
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
		fail("mclk-rate", "peer measure failed")
		return
	}
	mckHz := uint32(uint64(edges) * 1_000_000 / uint64(elapsedUS))
	mult := (mckHz + 8000) / 16000
	validMult := mult == 128 || mult == 256 || mult == 384 || mult == 512
	detail := "mck=" + utoa(mckHz) + "Hz mult=" + utoa(mult) + "x"
	if validMult && withinPct(mckHz, mult*16000, 3) {
		pass("mclk-rate", detail)
	} else {
		fail("mclk-rate", detail)
	}
}
