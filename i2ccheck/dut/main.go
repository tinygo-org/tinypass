//go:build tinygo

// DUT firmware for the I2C hardware test. Runs controller tests against an
// ATmega328P or RP2040 peer in hardware I2C target mode at address 0x42.
package main

import (
	"machine"
	"time"

	"github.com/tinygo-org/tinypass/internal/dut"
)

const (
	peerAddr   = 0x42
	regID      = 0x00
	regRAM     = 0x10
	regWrCount = 0x30
)

func idByte(i int) byte {
	return byte(0xA0 + i)
}

func main() {
	dut.ConfigureLink(dut.CtrlBaud)

	for {
		cmd := dut.WaitStart('g', 'r', 'v')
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

func peerCmdOK(c byte, args ...byte) bool {
	dut.DrainLink()
	f := dut.Cmd(c)
	for _, a := range args {
		f.Byte(a)
	}
	dut.Send()
	b, ok := dut.ReadLinkByte(300 * time.Millisecond)
	return ok && b == 'K'
}

func peerStats() (txCount, txNack, wrCount uint8, ok bool) {
	dut.DrainLink()
	dut.Cmd('S')
	dut.Send()
	var buf [4]byte
	if !dut.ReadLinkBytes(buf[:], 300*time.Millisecond) || buf[0] != 'S' {
		return 0, 0, 0, false
	}
	return buf[1], buf[2], buf[3], true
}

// peerRestarts returns the repeated START count of the last transfer.
// known is false when the peer cannot detect repeated STARTs.
func peerRestarts() (n uint8, known, ok bool) {
	dut.DrainLink()
	dut.Cmd('R')
	dut.Send()
	var buf [2]byte
	if !dut.ReadLinkBytes(buf[:], 300*time.Millisecond) || buf[0] != 'R' {
		return 0, false, false
	}
	return buf[1], buf[1] != 0xFF, true
}

func runRateChecks(tag string, freq uint32) {
	if err := i2cBus.Configure(machine.I2CConfig{Frequency: freq}); err != nil {
		dut.Fail("cfg-"+tag, err.Error())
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
		dut.Pass("scan-"+tag, "found=0x"+dut.HexByte(peerAddr)+" elapsed="+dut.Itoa64(scanMs)+"ms")
	} else {
		dut.Fail("scan-"+tag, "foundPeer="+dut.Btoa(foundPeer)+" count="+dut.Utoa(foundCount)+" elapsed="+dut.Itoa64(scanMs)+"ms")
	}

	// ReadRegister of 1, 2, 3, and 16 bytes from ID register.
	for _, n := range []int{1, 2, 3, 16} {
		name := "read" + dut.Utoa(uint32(n)) + "-" + tag
		buf := make([]byte, n)
		if err := i2cBus.ReadRegister(peerAddr, regID, buf); err != nil {
			dut.Fail(name, err.Error())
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
			dut.Pass(name, "bytes="+dut.Utoa(uint32(n))+" nack=1")
		} else {
			dut.Fail(name, "wrong="+dut.Utoa(wrong)+" ok="+dut.Btoa(ok)+" peerSent="+dut.Utoa(uint32(txCount))+" peerNack="+dut.Utoa(uint32(txNack)))
		}
	}

	// WriteRegister followed by ReadRegister.
	var wr [16]byte
	for i := range wr {
		wr[i] = byte(0x30 + i*7)
	}
	if err := i2cBus.WriteRegister(peerAddr, regRAM, wr[:]); err != nil {
		dut.Fail("rw-"+tag, "write: "+err.Error())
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
			dut.Pass("rw-"+tag, "bytes=16")
		} else {
			dut.Fail("rw-"+tag, "errCnt="+dut.ErrText(errCnt)+" errRd="+dut.ErrText(errRd)+" cnt="+dut.Utoa(uint32(cnt[0]))+" wrong="+dut.Utoa(wrong))
		}
	}

	// Explicit repeated START via Tx with both w and r.
	var rbuf [4]byte
	if err := i2cBus.Tx(peerAddr, []byte{regID + 4}, rbuf[:]); err != nil {
		dut.Fail("restart-"+tag, err.Error())
	} else {
		wrong := uint32(0)
		for i := range rbuf {
			if rbuf[i] != idByte(i+4) {
				wrong++
			}
		}
		if wrong == 0 {
			dut.Pass("restart-"+tag, "bytes=4")
		} else {
			dut.Fail("restart-"+tag, "wrong="+dut.Utoa(wrong))
		}
	}
	n, known, ok := peerRestarts()
	switch {
	case !ok:
		dut.Fail("restart-detect-"+tag, "peer cmd failed")
	case !known:
		println("# restart-detect-" + tag + " skipped, peer cannot detect repeated START")
	case n == 1:
		dut.Pass("restart-detect-"+tag, "restarts=1")
	default:
		dut.Fail("restart-detect-"+tag, "restarts="+dut.Utoa(uint32(n))+", want 1 (STOP between write and read?)")
	}
}

func runSuite() {
	peerOK := false
	dut.RunGroup("ping", func() {
		if dut.PingPeer() {
			peerOK = true
			dut.Pass("ping", "ok")
		} else {
			dut.Fail("ping", "no peer reply")
		}
	})
	if !peerOK {
		return
	}

	_ = peerCmdOK('E')

	dut.RunGroup("100khz", func() {
		runRateChecks("100k", 100_000)
	})

	dut.RunGroup("400khz", func() {
		runRateChecks("400k", 400_000)
	})

	dut.RunGroup("stuckbus", func() {
		if !peerCmdOK('L', 1) {
			dut.Fail("stuck-detect", "peer cmd failed")
			return
		}
		time.Sleep(5 * time.Millisecond)
		err := i2cBus.Configure(machine.I2CConfig{Frequency: 100_000})
		_ = peerCmdOK('L', 0)
		time.Sleep(5 * time.Millisecond)
		if err != nil {
			dut.Pass("stuck-detect", err.Error())
		} else {
			dut.Fail("stuck-detect", "Configure succeeded while SDA held low")
		}

		if err := i2cBus.Configure(machine.I2CConfig{Frequency: 100_000}); err != nil {
			dut.Fail("stuck-recover", "configure: "+err.Error())
			return
		}
		var buf [4]byte
		if err := i2cBus.ReadRegister(peerAddr, regID, buf[:]); err != nil {
			dut.Fail("stuck-recover", "read: "+err.Error())
			return
		}
		if buf[0] == idByte(0) && buf[3] == idByte(3) {
			dut.Pass("stuck-recover", "ok")
		} else {
			dut.Fail("stuck-recover", "got "+dut.HexByte(buf[0])+".."+dut.HexByte(buf[3]))
		}
	})

	dut.RunGroup("busdrop", func() {
		if err := i2cBus.Configure(machine.I2CConfig{Frequency: 100_000}); err != nil {
			dut.Fail("busdrop", "configure: "+err.Error())
			return
		}
		if !peerCmdOK('D', 2) {
			dut.Fail("busdrop", "peer cmd failed")
			return
		}
		var wr [8]byte
		err := i2cBus.WriteRegister(peerAddr, regRAM, wr[:])
		_ = peerCmdOK('E')
		if err != nil {
			dut.Pass("busdrop-err", err.Error())
		} else {
			dut.Fail("busdrop-err", "expected error when peer dropped mid-transfer")
		}

		var buf [4]byte
		if err := i2cBus.ReadRegister(peerAddr, regID, buf[:]); err != nil {
			dut.Fail("busdrop-recover", "read: "+err.Error())
			return
		}
		if buf[0] == idByte(0) && buf[3] == idByte(3) {
			dut.Pass("busdrop-recover", "ok")
		} else {
			dut.Fail("busdrop-recover", "got "+dut.HexByte(buf[0])+".."+dut.HexByte(buf[3]))
		}
	})
	dut.RunGroup("stretch", runStretch)
	dut.RunGroup("busy", runBusBusy)
}

const (
	stretchTicks = 100 // peer stretches SCL for 1 s, in 10 ms units
	busyMs       = 50
)

func readIDOK(name string) {
	var buf [4]byte
	if err := i2cBus.ReadRegister(peerAddr, regID, buf[:]); err != nil {
		dut.Fail(name, err.Error())
		return
	}
	if buf[0] == idByte(0) && buf[3] == idByte(3) {
		dut.Pass(name, "ok")
	} else {
		dut.Fail(name, "got "+dut.HexByte(buf[0])+".."+dut.HexByte(buf[3]))
	}
}

func runStretch() {
	if err := i2cBus.Configure(machine.I2CConfig{Frequency: 100_000}); err != nil {
		dut.Fail("stretch", "configure: "+err.Error())
		return
	}
	if !peerCmdOK('T', stretchTicks) {
		dut.Fail("stretch", "peer cmd failed")
		return
	}
	println("# peer stretches SCL for " + dut.Utoa(stretchTicks*10) + "ms after the read address")
	start := time.Now()
	var buf [4]byte
	err := i2cBus.ReadRegister(peerAddr, regID, buf[:])
	ms := time.Since(start).Milliseconds()
	time.Sleep(stretchTicks*10*time.Millisecond + 200*time.Millisecond - time.Since(start))
	_ = peerCmdOK('E')
	switch {
	case err != nil && ms < stretchTicks*10:
		dut.Pass("stretch-timeout", err.Error()+" after "+dut.Itoa64(ms)+"ms")
	case err != nil:
		dut.Fail("stretch-timeout", err.Error()+" only after "+dut.Itoa64(ms)+"ms")
	default:
		dut.Fail("stretch-timeout", "returned nil after "+dut.Itoa64(ms)+"ms, want an error before the stretch ends")
	}
	readIDOK("stretch-recover")
}

func runBusBusy() {
	if err := i2cBus.Configure(machine.I2CConfig{Frequency: 100_000}); err != nil {
		dut.Fail("busy", "configure: "+err.Error())
		return
	}
	if !peerCmdOK('B', busyMs) {
		dut.Fail("busy", "peer cmd failed")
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
		dut.Fail("busy-wait", "returned after "+dut.Itoa64(ms)+"ms, err="+dut.ErrText(err))
	case err != nil:
		dut.Pass("busy-wait", err.Error()+" after "+dut.Itoa64(ms)+"ms")
	case idOK:
		dut.Pass("busy-wait", "waited "+dut.Itoa64(ms)+"ms for STOP")
	default:
		dut.Fail("busy-wait", "returned nil with "+dut.HexByte(buf[0])+".."+dut.HexByte(buf[3])+" while another controller held the bus")
	}
	readIDOK("busy-recover")
}

func runResetTrigger() {
	if !dut.PingPeer() {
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
	if !dut.PingPeer() {
		dut.Fail("reset-ping", "no peer reply")
		return
	}
	if err := i2cBus.Configure(machine.I2CConfig{Frequency: 100_000}); err != nil {
		dut.Fail("reset-configure", err.Error())
		return
	}
	var buf [16]byte
	if err := i2cBus.ReadRegister(peerAddr, regID, buf[:]); err != nil {
		dut.Fail("reset-read", err.Error())
		return
	}
	wrong := uint32(0)
	for i := range buf {
		if buf[i] != idByte(i) {
			wrong++
		}
	}
	if wrong == 0 {
		dut.Pass("reset-read", "bytes=16")
	} else {
		dut.Fail("reset-read", "wrong="+dut.Utoa(wrong))
	}
}
