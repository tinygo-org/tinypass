//go:build tinygo

// DUT firmware for the SPI hardware test. Runs controller tests against an
// ATmega328P peer in hardware SPI target mode.
package main

import (
	"machine"
	"time"

	"github.com/tinygo-org/tinypass/internal/dut"
)

// Peer Timer1 runs at 16 MHz.
const peerClockHz = 16_000_000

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

func main() {
	dut.ConfigureLink(dut.CtrlBaud)
	csPin.Configure(machine.PinConfig{Mode: machine.PinOutput})
	csPin.High()

	for {
		dut.WaitStart('g')
		runSuite()
		println("DONE")
	}
}

func pattern(i uint16, seed byte) byte {
	return byte(i*167+(i>>8)*13) + seed
}

func armPeer(mode uint8, lsb bool, count uint16, rxSeed, txSeed byte) bool {
	dut.DrainLink()
	var lsbByte byte
	if lsb {
		lsbByte = 1
	}
	dut.Cmd('X').Byte(mode).Byte(lsbByte).U16(count).Byte(rxSeed).Byte(txSeed)
	dut.Send()
	b, ok := dut.ReadLinkByte(300 * time.Millisecond)
	return ok && b == 'K'
}

func readPeerResult() (got, wrong uint16, ok bool) {
	var buf [5]byte
	if !dut.ReadLinkBytes(buf[:], 1*time.Second) || buf[0] != 'X' {
		return 0, 0, false
	}
	return dut.GetU16(buf[1:3]), dut.GetU16(buf[3:5]), true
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

	dut.RunGroup("modes", func() {
		const n = 32
		for mode := uint8(0); mode < 4; mode++ {
			for _, lsb := range []bool{false, true} {
				order := "msb"
				if lsb {
					order = "lsb"
				}
				name := "mode" + dut.Utoa(uint32(mode)) + "-" + order
				if err := spiBus.Configure(spiPins(machine.SPIConfig{
					Frequency: 250_000,
					Mode:      mode,
					LSBFirst:  lsb,
				})); err != nil {
					dut.Fail(name, err.Error())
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
					dut.Fail(name, errStr)
				} else if dutWrong == 0 && got == n && peerWrong == 0 {
					dut.Pass(name, "bytes="+dut.Utoa(n))
				} else {
					dut.Fail(name, "dutWrong="+dut.Utoa(uint32(dutWrong))+" peerGot="+dut.Utoa(uint32(got))+" peerWrong="+dut.Utoa(uint32(peerWrong)))
				}
			}
		}
	})

	dut.RunGroup("txapi", func() {
		if err := spiBus.Configure(spiPins(machine.SPIConfig{Frequency: 250_000, Mode: 0})); err != nil {
			dut.Fail("txapi-cfg", err.Error())
			return
		}

		// Single-byte Transfer loop.
		const n = 16
		if !armPeer(0, false, n, 0x21, 0x94) {
			dut.Fail("transfer", "peer did not arm")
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
				dut.Pass("transfer", "bytes="+dut.Utoa(n))
			} else {
				dut.Fail("transfer", "ok="+dut.Btoa(ok)+" dutWrong="+dut.Utoa(uint32(dutWrong))+" peerGot="+dut.Utoa(uint32(got))+" peerWrong="+dut.Utoa(uint32(peerWrong)))
			}
		}

		// Write-only Tx(w, nil).
		if !armPeer(0, false, n, 0x33, 0x00) {
			dut.Fail("tx-write-only", "peer did not arm")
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
				dut.Pass("tx-write-only", "bytes="+dut.Utoa(n))
			} else {
				dut.Fail("tx-write-only", "err="+dut.ErrText(err)+" ok="+dut.Btoa(ok)+" peerGot="+dut.Utoa(uint32(got))+" peerWrong="+dut.Utoa(uint32(peerWrong)))
			}
		}

		// Read-only Tx(nil, r).
		if !armPeer(0, false, n, 0x00, 0x5A) {
			dut.Fail("tx-read-only", "peer did not arm")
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
				dut.Pass("tx-read-only", "bytes="+dut.Utoa(n))
			} else {
				dut.Fail("tx-read-only", "err="+dut.ErrText(err)+" ok="+dut.Btoa(ok)+" peerGot="+dut.Utoa(uint32(got))+" dutWrong="+dut.Utoa(uint32(dutWrong)))
			}
		}

		// CS framing: arm peer for 8 bytes but deassert CS after 4 bytes.
		if !armPeer(0, false, 8, 0x42, 0x77) {
			dut.Fail("cs-frame", "peer did not arm")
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
				dut.Pass("cs-frame", "got=4")
			} else {
				dut.Fail("cs-frame", "err="+dut.ErrText(err)+" ok="+dut.Btoa(ok)+" peerGot="+dut.Utoa(uint32(got))+" peerWrong="+dut.Utoa(uint32(peerWrong)))
			}
		}
	})

	dut.RunGroup("setbaud", func() {
		bs, ok := any(spiBus).(spiBaudSetter)
		if !ok {
			println("# setbaud skipped (SetBaudRate not supported)")
			return
		}
		if err := spiBus.Configure(spiPins(machine.SPIConfig{Frequency: 250_000, Mode: 0})); err != nil {
			dut.Fail("setbaud-cfg", err.Error())
			return
		}
		for _, rate := range []uint32{125_000, 100_000, 250_000} {
			name := "setbaud-" + dut.Utoa(rate)
			if err := bs.SetBaudRate(rate); err != nil {
				dut.Fail(name, err.Error())
				continue
			}
			actual := bs.GetBaudRate()
			dutWrong, got, peerWrong, errStr := runTransferCheck(0, false, 16, 0x61, 0xC2)
			if errStr != "" {
				dut.Fail(name, errStr)
			} else if actual <= rate && dutWrong == 0 && got == 16 && peerWrong == 0 {
				dut.Pass(name, "actual="+dut.Utoa(actual))
			} else {
				dut.Fail(name, "actual="+dut.Utoa(actual)+" dutWrong="+dut.Utoa(uint32(dutWrong))+" peerGot="+dut.Utoa(uint32(got))+" peerWrong="+dut.Utoa(uint32(peerWrong)))
			}
		}
	})

	dut.RunGroup("rates", func() {
		var maxOK uint32
		for _, rate := range []uint32{250_000, 500_000, 1_000_000, 2_000_000} {
			if err := spiBus.Configure(spiPins(machine.SPIConfig{Frequency: rate, Mode: 0})); err != nil {
				println("# rate " + dut.Utoa(rate) + " configure err: " + err.Error())
				continue
			}
			dutWrong, got, peerWrong, errStr := runTransferCheck(0, false, 32, 0x19, 0xE4)
			if errStr == "" && dutWrong == 0 && got == 32 && peerWrong == 0 {
				maxOK = rate
				println("# rate " + dut.Utoa(rate) + " ok (actual=" + dut.Utoa(spiActualBaud(rate)) + ")")
			} else {
				println("# rate " + dut.Utoa(rate) + " failed (err=" + errStr + " dutWrong=" + dut.Utoa(uint32(dutWrong)) + " peerGot=" + dut.Utoa(uint32(got)) + " peerWrong=" + dut.Utoa(uint32(peerWrong)) + ")")
				break
			}
		}
		if maxOK >= 250_000 {
			dut.Pass("max-peer-rate", "max="+dut.Utoa(maxOK)+"Hz")
		} else {
			dut.Fail("max-peer-rate", "max="+dut.Utoa(maxOK)+"Hz")
		}
	})

	dut.RunGroup("sckfreq", func() {
		_, hasGetBaud := any(spiBus).(spiBaudSetter)
		// mayReject marks rates below the minimum of some drivers, which
		// may return an error instead of running faster.
		tests := []struct {
			name      string
			req       uint32
			needGet   bool
			mayReject bool
		}{
			{"sck-100khz", 100_000, false, false},
			{"sck-50khz", 50_000, false, true},
			{"sck-min", 11_719, true, false},
		}
		for _, tc := range tests {
			if tc.needGet && !hasGetBaud {
				println("# " + tc.name + " skipped (GetBaudRate not supported)")
				continue
			}
			if err := spiBus.Configure(spiPins(machine.SPIConfig{Frequency: tc.req, Mode: 0})); err != nil {
				if tc.mayReject {
					println("# " + tc.name + " skipped (" + err.Error() + ")")
				} else {
					dut.Fail(tc.name, err.Error())
				}
				continue
			}
			actual := spiActualBaud(tc.req)
			dut.DrainLink()
			dut.Cmd('R').U16(1)
			dut.Send()
			if b, ok := dut.ReadLinkByte(300 * time.Millisecond); !ok || b != 'K' {
				dut.Fail(tc.name, "peer did not arm")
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
				dut.Fail(tc.name, err.Error())
				continue
			}

			var buf [9]byte
			if !dut.ReadLinkBytes(buf[:], 1*time.Second) || buf[0] != 'R' {
				dut.Fail(tc.name, "peer timeout")
				continue
			}
			edges := dut.GetU32(buf[1:5])
			ticks := dut.GetU32(buf[5:9])
			if edges != 8 || ticks == 0 {
				dut.Fail(tc.name, "edges="+dut.Utoa(edges)+" ticks="+dut.Utoa(ticks))
				continue
			}
			measuredHz := uint32(uint64(edges-1) * peerClockHz / uint64(ticks))
			lo := actual * 95 / 100
			hi := actual * 105 / 100
			detail := "measured=" + dut.Utoa(measuredHz) + "Hz expected=" + dut.Utoa(actual) + "Hz requested=" + dut.Utoa(tc.req) + "Hz edges=" + dut.Utoa(edges)
			switch {
			case measuredHz > tc.req*103/100:
				dut.Fail(tc.name, "faster than requested "+detail)
			case measuredHz >= lo && measuredHz <= hi:
				dut.Pass(tc.name, detail)
			default:
				dut.Fail(tc.name, detail)
			}
		}
	})
}
