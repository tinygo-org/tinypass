//go:build tinygo

// DUT firmware for the SPI hardware test. Runs controller tests against an
// ATmega328P peer in hardware SPI target mode.
package main

import (
	"machine"
	"time"
)

const (
	ctrlBaud = 115200
	// Peer Timer1 runs at 16 MHz.
	peerClockHz = 16_000_000
)

type spiBaudSetter interface {
	SetBaudRate(uint32) error
	GetBaudRate() uint32
}

func spiActualBaud(req uint32) uint32 {
	if bs, ok := any(spiBus).(spiBaudSetter); ok {
		return bs.GetBaudRate()
	}
	return req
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
	csPin.Configure(machine.PinConfig{Mode: machine.PinOutput})
	csPin.High()

	for {
		waitStart()
		runSuite()
		println("DONE")
	}
}

func waitStart() {
	next := time.Now()
	for {
		if b, err := machine.Serial.ReadByte(); err == nil && b == 'g' {
			return
		}
		if !time.Now().Before(next) {
			println("READY")
			next = time.Now().Add(time.Second)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func pattern(i uint16, seed byte) byte {
	return byte(i*167+(i>>8)*13) + seed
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

func armPeer(mode uint8, lsb bool, count uint16, rxSeed, txSeed byte) bool {
	drainLink()
	link.WriteByte('X')
	link.WriteByte(mode)
	if lsb {
		link.WriteByte(1)
	} else {
		link.WriteByte(0)
	}
	putU16(count)
	link.WriteByte(rxSeed)
	link.WriteByte(txSeed)
	b, ok := readLinkByte(300 * time.Millisecond)
	return ok && b == 'K'
}

func readPeerResult() (got, wrong uint16, ok bool) {
	var buf [5]byte
	if !readLinkBytes(buf[:], 1*time.Second) || buf[0] != 'X' {
		return 0, 0, false
	}
	return getU16(buf[1:3]), getU16(buf[3:5]), true
}

func runTransferCheck(mode uint8, lsb bool, count uint16, txSeed, rxSeed byte) (dutWrong, peerGot, peerWrong uint16, errStr string) {
	if !armPeer(mode, lsb, count, txSeed, rxSeed) {
		return 0, 0, 0, "peer did not arm"
	}

	w := make([]byte, count)
	r := make([]byte, count)
	for i := range w {
		w[i] = pattern(uint16(i), txSeed)
	}

	csPin.Low()
	time.Sleep(50 * time.Microsecond)
	err := spiBus.Tx(w, r)
	time.Sleep(50 * time.Microsecond)
	csPin.High()
	if err != nil {
		_, _, _ = readPeerResult()
		return 0, 0, 0, err.Error()
	}

	for i := range r {
		if r[i] != pattern(uint16(i), rxSeed) {
			dutWrong++
		}
	}

	got, wrong, ok := readPeerResult()
	if !ok {
		return dutWrong, 0, 0, "peer result timeout"
	}
	return dutWrong, got, wrong, ""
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

	runGroup("modes", func() {
		const n = 32
		for mode := uint8(0); mode < 4; mode++ {
			for _, lsb := range []bool{false, true} {
				order := "msb"
				if lsb {
					order = "lsb"
				}
				name := "mode" + utoa(uint32(mode)) + "-" + order
				if err := spiBus.Configure(spiPins(machine.SPIConfig{
					Frequency: 250_000,
					Mode:      mode,
					LSBFirst:  lsb,
				})); err != nil {
					fail(name, err.Error())
					continue
				}
				txSeed := byte(0x11 + mode*7)
				rxSeed := byte(0x83 + mode*11)
				if lsb {
					txSeed ^= 0x55
					rxSeed ^= 0xAA
				}
				dutWrong, got, peerWrong, errStr := runTransferCheck(mode, lsb, n, txSeed, rxSeed)
				if errStr != "" {
					fail(name, errStr)
				} else if dutWrong == 0 && got == n && peerWrong == 0 {
					pass(name, "bytes="+utoa(n))
				} else {
					fail(name, "dutWrong="+utoa(uint32(dutWrong))+" peerGot="+utoa(uint32(got))+" peerWrong="+utoa(uint32(peerWrong)))
				}
			}
		}
	})

	runGroup("txapi", func() {
		if err := spiBus.Configure(spiPins(machine.SPIConfig{Frequency: 250_000, Mode: 0})); err != nil {
			fail("txapi-cfg", err.Error())
			return
		}

		// Single-byte Transfer loop.
		const n = 16
		if !armPeer(0, false, n, 0x21, 0x94) {
			fail("transfer", "peer did not arm")
		} else {
			var dutWrong uint16
			csPin.Low()
			time.Sleep(50 * time.Microsecond)
			for i := uint16(0); i < n; i++ {
				b, err := spiBus.Transfer(pattern(i, 0x21))
				if err != nil {
					dutWrong++
					continue
				}
				if b != pattern(i, 0x94) {
					dutWrong++
				}
			}
			time.Sleep(50 * time.Microsecond)
			csPin.High()
			got, peerWrong, ok := readPeerResult()
			if ok && dutWrong == 0 && got == n && peerWrong == 0 {
				pass("transfer", "bytes="+utoa(n))
			} else {
				fail("transfer", "ok="+btoa(ok)+" dutWrong="+utoa(uint32(dutWrong))+" peerGot="+utoa(uint32(got))+" peerWrong="+utoa(uint32(peerWrong)))
			}
		}

		// Write-only Tx(w, nil).
		if !armPeer(0, false, n, 0x33, 0x00) {
			fail("tx-write-only", "peer did not arm")
		} else {
			w := make([]byte, n)
			for i := range w {
				w[i] = pattern(uint16(i), 0x33)
			}
			csPin.Low()
			time.Sleep(50 * time.Microsecond)
			err := spiBus.Tx(w, nil)
			time.Sleep(50 * time.Microsecond)
			csPin.High()
			got, peerWrong, ok := readPeerResult()
			if err == nil && ok && got == n && peerWrong == 0 {
				pass("tx-write-only", "bytes="+utoa(n))
			} else {
				fail("tx-write-only", "err="+errText(err)+" ok="+btoa(ok)+" peerGot="+utoa(uint32(got))+" peerWrong="+utoa(uint32(peerWrong)))
			}
		}

		// Read-only Tx(nil, r).
		if !armPeer(0, false, n, 0x00, 0x5A) {
			fail("tx-read-only", "peer did not arm")
		} else {
			r := make([]byte, n)
			csPin.Low()
			time.Sleep(50 * time.Microsecond)
			err := spiBus.Tx(nil, r)
			time.Sleep(50 * time.Microsecond)
			csPin.High()
			var dutWrong uint16
			for i := range r {
				if r[i] != pattern(uint16(i), 0x5A) {
					dutWrong++
				}
			}
			got, _, ok := readPeerResult()
			if err == nil && ok && got == n && dutWrong == 0 {
				pass("tx-read-only", "bytes="+utoa(n))
			} else {
				fail("tx-read-only", "err="+errText(err)+" ok="+btoa(ok)+" peerGot="+utoa(uint32(got))+" dutWrong="+utoa(uint32(dutWrong)))
			}
		}

		// CS framing: arm peer for 8 bytes but deassert CS after 4 bytes.
		if !armPeer(0, false, 8, 0x42, 0x77) {
			fail("cs-frame", "peer did not arm")
		} else {
			w := make([]byte, 4)
			r := make([]byte, 4)
			for i := range w {
				w[i] = pattern(uint16(i), 0x42)
			}
			csPin.Low()
			time.Sleep(50 * time.Microsecond)
			err := spiBus.Tx(w, r)
			time.Sleep(50 * time.Microsecond)
			csPin.High()
			got, peerWrong, ok := readPeerResult()
			if err == nil && ok && got == 4 && peerWrong == 0 {
				pass("cs-frame", "got=4")
			} else {
				fail("cs-frame", "err="+errText(err)+" ok="+btoa(ok)+" peerGot="+utoa(uint32(got))+" peerWrong="+utoa(uint32(peerWrong)))
			}
		}
	})

	runGroup("setbaud", func() {
		bs, ok := any(spiBus).(spiBaudSetter)
		if !ok {
			println("# setbaud skipped (SetBaudRate not supported)")
			return
		}
		if err := spiBus.Configure(spiPins(machine.SPIConfig{Frequency: 250_000, Mode: 0})); err != nil {
			fail("setbaud-cfg", err.Error())
			return
		}
		for _, rate := range []uint32{125_000, 100_000, 250_000} {
			name := "setbaud-" + utoa(rate)
			if err := bs.SetBaudRate(rate); err != nil {
				fail(name, err.Error())
				continue
			}
			actual := bs.GetBaudRate()
			dutWrong, got, peerWrong, errStr := runTransferCheck(0, false, 16, 0x61, 0xC2)
			if errStr != "" {
				fail(name, errStr)
			} else if actual <= rate && dutWrong == 0 && got == 16 && peerWrong == 0 {
				pass(name, "actual="+utoa(actual))
			} else {
				fail(name, "actual="+utoa(actual)+" dutWrong="+utoa(uint32(dutWrong))+" peerGot="+utoa(uint32(got))+" peerWrong="+utoa(uint32(peerWrong)))
			}
		}
	})

	runGroup("rates", func() {
		var maxOK uint32
		for _, rate := range []uint32{250_000, 500_000, 1_000_000, 2_000_000} {
			if err := spiBus.Configure(spiPins(machine.SPIConfig{Frequency: rate, Mode: 0})); err != nil {
				println("# rate " + utoa(rate) + " configure err: " + err.Error())
				continue
			}
			dutWrong, got, peerWrong, errStr := runTransferCheck(0, false, 32, 0x19, 0xE4)
			if errStr == "" && dutWrong == 0 && got == 32 && peerWrong == 0 {
				maxOK = rate
				println("# rate " + utoa(rate) + " ok (actual=" + utoa(spiActualBaud(rate)) + ")")
			} else {
				println("# rate " + utoa(rate) + " failed (err=" + errStr + " dutWrong=" + utoa(uint32(dutWrong)) + " peerGot=" + utoa(uint32(got)) + " peerWrong=" + utoa(uint32(peerWrong)) + ")")
				break
			}
		}
		if maxOK >= 250_000 {
			pass("max-peer-rate", "max="+utoa(maxOK)+"Hz")
		} else {
			fail("max-peer-rate", "max="+utoa(maxOK)+"Hz")
		}
	})

	runGroup("sckfreq", func() {
		_, hasGetBaud := any(spiBus).(spiBaudSetter)
		tests := []struct {
			name    string
			req     uint32
			needGet bool
		}{
			{"sck-100khz", 100_000, false},
			{"sck-min", 11_719, true},
		}
		for _, tc := range tests {
			if tc.needGet && !hasGetBaud {
				println("# " + tc.name + " skipped (GetBaudRate not supported)")
				continue
			}
			if err := spiBus.Configure(spiPins(machine.SPIConfig{Frequency: tc.req, Mode: 0})); err != nil {
				fail(tc.name, err.Error())
				continue
			}
			actual := spiActualBaud(tc.req)
			drainLink()
			link.WriteByte('R')
			putU16(1)
			if b, ok := readLinkByte(300 * time.Millisecond); !ok || b != 'K' {
				fail(tc.name, "peer did not arm")
				continue
			}

			// Measure within a single byte (8 rising edges, 7 bit intervals) so
			// inter-byte software or hardware gaps do not skew the clock period.
			csPin.Low()
			time.Sleep(50 * time.Microsecond)
			_, err := spiBus.Transfer(0x00)
			time.Sleep(50 * time.Microsecond)
			csPin.High()
			if err != nil {
				fail(tc.name, err.Error())
				continue
			}

			var buf [9]byte
			if !readLinkBytes(buf[:], 1*time.Second) || buf[0] != 'R' {
				fail(tc.name, "peer timeout")
				continue
			}
			edges := getU32(buf[1:5])
			ticks := getU32(buf[5:9])
			if edges != 8 || ticks == 0 {
				fail(tc.name, "edges="+utoa(edges)+" ticks="+utoa(ticks))
				continue
			}
			measuredHz := uint32(uint64(edges-1) * peerClockHz / uint64(ticks))
			lo := actual * 95 / 100
			hi := actual * 105 / 100
			detail := "measured=" + utoa(measuredHz) + "Hz expected=" + utoa(actual) + "Hz edges=" + utoa(edges)
			if measuredHz >= lo && measuredHz <= hi {
				pass(tc.name, detail)
			} else {
				fail(tc.name, detail)
			}
		}
	})
}
