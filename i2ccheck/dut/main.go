//go:build tinygo

// DUT firmware for the I2C hardware test. Runs controller tests against an
// ATmega328P or RP2040 peer in hardware I2C target mode at address 0x42.
package main

import (
	"machine"
	"time"
)

const (
	ctrlBaud   = 115200
	peerAddr   = 0x42
	regID      = 0x00
	regRAM     = 0x10
	regWrCount = 0x30
	hexDigits  = "0123456789abcdef"
)

func idByte(i int) byte {
	return byte(0xA0 + i)
}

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

func hexByte(b byte) string {
	return string([]byte{hexDigits[b>>4], hexDigits[b&0x0F]})
}

func btoa(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func errText(err error) string {
	if err == nil {
		return "nil"
	}
	return err.Error()
}

func main() {
	link.Configure(linkPins(machine.UARTConfig{BaudRate: ctrlBaud}))

	for {
		cmd := waitStart()
		switch cmd {
		case 'g':
			runSuite()
			println("DONE")
		case 'r':
			runResetTrigger()
		case 'v':
			runPostResetVerify()
			println("DONE")
		}
	}
}

func waitStart() byte {
	next := time.Now()
	for {
		if b, err := machine.Serial.ReadByte(); err == nil {
			if b == 'g' || b == 'r' || b == 'v' {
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

func peerCmdOK(cmd ...byte) bool {
	drainLink()
	for _, b := range cmd {
		link.WriteByte(b)
	}
	b, ok := readLinkByte(300 * time.Millisecond)
	return ok && b == 'K'
}

func peerStats() (txCount, txNack, wrCount uint8, ok bool) {
	drainLink()
	link.WriteByte('S')
	var buf [4]byte
	if !readLinkBytes(buf[:], 300*time.Millisecond) || buf[0] != 'S' {
		return 0, 0, 0, false
	}
	return buf[1], buf[2], buf[3], true
}

// peerRestarts returns the repeated START count of the last transfer.
// known is false when the peer cannot detect repeated STARTs.
func peerRestarts() (n uint8, known, ok bool) {
	drainLink()
	link.WriteByte('R')
	var buf [2]byte
	if !readLinkBytes(buf[:], 300*time.Millisecond) || buf[0] != 'R' {
		return 0, false, false
	}
	return buf[1], buf[1] != 0xFF, true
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

func runRateChecks(tag string, freq uint32) {
	if err := i2cBus.Configure(machine.I2CConfig{Frequency: freq}); err != nil {
		fail("cfg-"+tag, err.Error())
		return
	}

	// Address scan 0x08..0x77.
	scanStart := time.Now()
	foundCount := uint32(0)
	foundPeer := false
	for addr := uint16(0x08); addr <= 0x77; addr++ {
		if err := i2cBus.Tx(addr, nil, nil); err == nil {
			foundCount++
			if addr == peerAddr {
				foundPeer = true
			}
		}
	}
	scanMs := time.Since(scanStart).Milliseconds()
	if foundPeer && foundCount == 1 && scanMs < 500 {
		pass("scan-"+tag, "found=0x"+hexByte(peerAddr)+" elapsed="+itoa64(scanMs)+"ms")
	} else {
		fail("scan-"+tag, "foundPeer="+btoa(foundPeer)+" count="+utoa(foundCount)+" elapsed="+itoa64(scanMs)+"ms")
	}

	// ReadRegister of 1, 2, 3, and 16 bytes from ID register.
	for _, n := range []int{1, 2, 3, 16} {
		name := "read" + utoa(uint32(n)) + "-" + tag
		buf := make([]byte, n)
		if err := i2cBus.ReadRegister(peerAddr, regID, buf); err != nil {
			fail(name, err.Error())
			continue
		}
		wrong := uint32(0)
		for i := 0; i < n; i++ {
			if buf[i] != idByte(i) {
				wrong++
			}
		}
		txCount, txNack, _, ok := peerStats()
		if wrong == 0 && ok && int(txCount) == n && txNack == 1 {
			pass(name, "bytes="+utoa(uint32(n))+" nack=1")
		} else {
			fail(name, "wrong="+utoa(wrong)+" ok="+btoa(ok)+" peerSent="+utoa(uint32(txCount))+" peerNack="+utoa(uint32(txNack)))
		}
	}

	// WriteRegister followed by ReadRegister.
	var wr [16]byte
	for i := range wr {
		wr[i] = byte(0x30 + i*7)
	}
	if err := i2cBus.WriteRegister(peerAddr, regRAM, wr[:]); err != nil {
		fail("rw-"+tag, "write: "+err.Error())
	} else {
		var cnt [1]byte
		var rd [16]byte
		errCnt := i2cBus.ReadRegister(peerAddr, regWrCount, cnt[:])
		errRd := i2cBus.ReadRegister(peerAddr, regRAM, rd[:])
		wrong := uint32(0)
		for i := range wr {
			if rd[i] != wr[i] {
				wrong++
			}
		}
		if errCnt == nil && errRd == nil && cnt[0] == 16 && wrong == 0 {
			pass("rw-"+tag, "bytes=16")
		} else {
			fail("rw-"+tag, "errCnt="+errText(errCnt)+" errRd="+errText(errRd)+" cnt="+utoa(uint32(cnt[0]))+" wrong="+utoa(wrong))
		}
	}

	// Explicit repeated START via Tx with both w and r.
	var rbuf [4]byte
	if err := i2cBus.Tx(peerAddr, []byte{regID + 4}, rbuf[:]); err != nil {
		fail("restart-"+tag, err.Error())
	} else {
		wrong := uint32(0)
		for i := range rbuf {
			if rbuf[i] != idByte(i+4) {
				wrong++
			}
		}
		if wrong == 0 {
			pass("restart-"+tag, "bytes=4")
		} else {
			fail("restart-"+tag, "wrong="+utoa(wrong))
		}
	}
	n, known, ok := peerRestarts()
	switch {
	case !ok:
		fail("restart-detect-"+tag, "peer cmd failed")
	case !known:
		println("# restart-detect-" + tag + " skipped, peer cannot detect repeated START")
	case n == 1:
		pass("restart-detect-"+tag, "restarts=1")
	default:
		fail("restart-detect-"+tag, "restarts="+utoa(uint32(n))+", want 1 (STOP between write and read?)")
	}
}

func runSuite() {
	peerOK := false
	runGroup("ping", func() {
		if pingPeer() {
			peerOK = true
			pass("ping", "ok")
		} else {
			fail("ping", "no peer reply")
		}
	})
	if !peerOK {
		return
	}

	_ = peerCmdOK('E')

	runGroup("100khz", func() {
		runRateChecks("100k", 100_000)
	})

	runGroup("400khz", func() {
		runRateChecks("400k", 400_000)
	})

	runGroup("stuckbus", func() {
		if !peerCmdOK('L', 1) {
			fail("stuck-detect", "peer cmd failed")
			return
		}
		time.Sleep(5 * time.Millisecond)
		err := i2cBus.Configure(machine.I2CConfig{Frequency: 100_000})
		_ = peerCmdOK('L', 0)
		time.Sleep(5 * time.Millisecond)
		if err != nil {
			pass("stuck-detect", err.Error())
		} else {
			fail("stuck-detect", "Configure succeeded while SDA held low")
		}

		if err := i2cBus.Configure(machine.I2CConfig{Frequency: 100_000}); err != nil {
			fail("stuck-recover", "configure: "+err.Error())
			return
		}
		var buf [4]byte
		if err := i2cBus.ReadRegister(peerAddr, regID, buf[:]); err != nil {
			fail("stuck-recover", "read: "+err.Error())
			return
		}
		if buf[0] == idByte(0) && buf[3] == idByte(3) {
			pass("stuck-recover", "ok")
		} else {
			fail("stuck-recover", "got "+hexByte(buf[0])+".."+hexByte(buf[3]))
		}
	})

	runGroup("busdrop", func() {
		if err := i2cBus.Configure(machine.I2CConfig{Frequency: 100_000}); err != nil {
			fail("busdrop", "configure: "+err.Error())
			return
		}
		if !peerCmdOK('D', 2) {
			fail("busdrop", "peer cmd failed")
			return
		}
		var wr [8]byte
		err := i2cBus.WriteRegister(peerAddr, regRAM, wr[:])
		_ = peerCmdOK('E')
		if err != nil {
			pass("busdrop-err", err.Error())
		} else {
			fail("busdrop-err", "expected error when peer dropped mid-transfer")
		}

		var buf [4]byte
		if err := i2cBus.ReadRegister(peerAddr, regID, buf[:]); err != nil {
			fail("busdrop-recover", err.Error())
			return
		}
		if buf[0] == idByte(0) && buf[3] == idByte(3) {
			pass("busdrop-recover", "ok")
		} else {
			fail("busdrop-recover", "got "+hexByte(buf[0])+".."+hexByte(buf[3]))
		}
	})
	runGroup("stretch", runStretch)
	runGroup("busy", runBusBusy)
}

const (
	stretchTicks = 100 // peer stretches SCL for 1 s, in 10 ms units
	busyMs       = 50
)

func readIDOK(name string) {
	var buf [4]byte
	if err := i2cBus.ReadRegister(peerAddr, regID, buf[:]); err != nil {
		fail(name, err.Error())
		return
	}
	if buf[0] == idByte(0) && buf[3] == idByte(3) {
		pass(name, "ok")
	} else {
		fail(name, "got "+hexByte(buf[0])+".."+hexByte(buf[3]))
	}
}

func runStretch() {
	if err := i2cBus.Configure(machine.I2CConfig{Frequency: 100_000}); err != nil {
		fail("stretch", "configure: "+err.Error())
		return
	}
	if !peerCmdOK('T', stretchTicks) {
		fail("stretch", "peer cmd failed")
		return
	}
	println("# peer stretches SCL for " + utoa(stretchTicks*10) + "ms after the read address")
	start := time.Now()
	var buf [4]byte
	err := i2cBus.ReadRegister(peerAddr, regID, buf[:])
	ms := time.Since(start).Milliseconds()
	time.Sleep(stretchTicks*10*time.Millisecond + 200*time.Millisecond - time.Since(start))
	_ = peerCmdOK('E')
	switch {
	case err != nil && ms < stretchTicks*10:
		pass("stretch-timeout", err.Error()+" after "+itoa64(ms)+"ms")
	case err != nil:
		fail("stretch-timeout", err.Error()+" only after "+itoa64(ms)+"ms")
	default:
		fail("stretch-timeout", "returned nil after "+itoa64(ms)+"ms, want an error before the stretch ends")
	}
	readIDOK("stretch-recover")
}

func runBusBusy() {
	if err := i2cBus.Configure(machine.I2CConfig{Frequency: 100_000}); err != nil {
		fail("busy", "configure: "+err.Error())
		return
	}
	if !peerCmdOK('B', busyMs) {
		fail("busy", "peer cmd failed")
		return
	}
	time.Sleep(2 * time.Millisecond)
	start := time.Now()
	var buf [4]byte
	err := i2cBus.ReadRegister(peerAddr, regID, buf[:])
	ms := time.Since(start).Milliseconds()
	time.Sleep(busyMs*time.Millisecond + 50*time.Millisecond - time.Since(start))
	idOK := buf[0] == idByte(0) && buf[3] == idByte(3)
	switch {
	case ms >= 1000:
		fail("busy-wait", "returned after "+itoa64(ms)+"ms, err="+errText(err))
	case err != nil:
		pass("busy-wait", err.Error()+" after "+itoa64(ms)+"ms")
	case idOK:
		pass("busy-wait", "waited "+itoa64(ms)+"ms for STOP")
	default:
		fail("busy-wait", "returned nil with "+hexByte(buf[0])+".."+hexByte(buf[3])+" while another controller held the bus")
	}
	readIDOK("busy-recover")
}

func runResetTrigger() {
	if !pingPeer() {
		return
	}
	_ = peerCmdOK('E')
	_ = i2cBus.Configure(machine.I2CConfig{Frequency: 100_000})
	_ = peerCmdOK('H')
	println("# resetting")
	time.Sleep(5 * time.Millisecond)

	// The peer stretches SCL for 60 ms on byte 2 so this polled read times out
	// first; right after we reset, the peer shifts 0x00 onto SDA so SDA stays
	// held low across reboot until Configure clocks SCL 9 times.
	var buf [16]byte
	_ = i2cBus.ReadRegister(peerAddr, regID, buf[:])
	machine.CPUReset()
}

func runPostResetVerify() {
	if !pingPeer() {
		fail("reset-ping", "no peer reply")
		return
	}
	if err := i2cBus.Configure(machine.I2CConfig{Frequency: 100_000}); err != nil {
		fail("reset-configure", err.Error())
		return
	}
	var buf [16]byte
	if err := i2cBus.ReadRegister(peerAddr, regID, buf[:]); err != nil {
		fail("reset-read", err.Error())
		return
	}
	wrong := uint32(0)
	for i := range buf {
		if buf[i] != idByte(i) {
			wrong++
		}
	}
	if wrong == 0 {
		pass("reset-read", "bytes=16")
	} else {
		fail("reset-read", "wrong="+utoa(wrong))
	}
}
