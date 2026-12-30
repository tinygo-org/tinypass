//go:build tinygo

// DUT firmware for the GPIO interrupt hardware test. Runs tests against an
// ATmega328P or RP2040 peer wired over UART (control) and GPIO pins.
package main

import (
	"machine"
	"sync/atomic"
	"time"

	"github.com/tinygo-org/tinypass/internal/dut"
)

const (
	// Peer timer protocol uses 16 MHz ticks (16 ticks per microsecond).
	peerTicksPerUS = 16

	maskOut1 = 1 << 0
	maskOut2 = 1 << 1
	maskBoth = maskOut1 | maskOut2
)

// formatTicksUS formats 16 MHz ticks as tenths of a microsecond (e.g. "2.5us").
func formatTicksUS(ticks uint32) string {
	tenths := (ticks*10 + peerTicksPerUS/2) / peerTicksPerUS
	return dut.Utoa(tenths/10) + "." + dut.Utoa(tenths%10) + "us"
}

func main() {
	dut.ConfigureLink(dut.CtrlBaud)
	edge1Pin.Configure(machine.PinConfig{Mode: machine.PinInput})
	edge2Pin.Configure(machine.PinConfig{Mode: machine.PinInput})
	respPin.Configure(machine.PinConfig{Mode: machine.PinOutput})
	respPin.Low()

	for {
		dut.WaitStart('g')
		runSuite()
		println("DONE")
	}
}

func setPeerOutputs(mask, level uint8) bool {
	dut.DrainLink()
	dut.Cmd('S').Byte(mask).Byte(level)
	dut.Send()
	b, ok := dut.ReadLinkByte(200 * time.Millisecond)
	return ok && b == 'S'
}

func drivePulses(mask uint8, count, highTicks, lowTicks uint16) bool {
	dut.DrainLink()
	dut.Cmd('G').Byte(mask).U16(count).U16(highTicks).U16(lowTicks).U16(0)
	dut.Send()
	durUS := uint64(count) * uint64(uint32(highTicks)+uint32(lowTicks)) / peerTicksPerUS
	timeout := time.Duration(durUS)*time.Microsecond + 1500*time.Millisecond
	b, ok := dut.ReadLinkByte(timeout)
	return ok && b == 'G'
}

func measureLatency(timeoutMs uint16) (uint32, bool) {
	dut.DrainLink()
	dut.Cmd('L').U16(timeoutMs)
	dut.Send()
	var buf [6]byte
	timeout := time.Duration(timeoutMs)*time.Millisecond + 500*time.Millisecond
	if !dut.ReadLinkBytes(buf[:], timeout) || buf[0] != 'L' {
		return 0, false
	}
	return dut.GetU32(buf[1:5]), buf[5] != 0
}

// armFall makes the peer latch a falling edge on the response pin.
func armFall() bool {
	dut.DrainLink()
	dut.Cmd('A')
	dut.Send()
	b, ok := dut.ReadLinkByte(200 * time.Millisecond)
	return ok && b == 'A'
}

// readFall reports whether the response pin fell since armFall, and its level.
func readFall() (fell, high, ok bool) {
	dut.DrainLink()
	dut.Cmd('Q')
	dut.Send()
	var buf [3]byte
	if !dut.ReadLinkBytes(buf[:], 200*time.Millisecond) || buf[0] != 'Q' {
		return false, false, false
	}
	return buf[1] != 0, buf[2] != 0, true
}

// checkFalls runs setup and then act, and counts the trials in which the
// response pin fell during act.
func checkFalls(name string, want uint32, setup, act func()) bool {
	const trials = 100
	var falls, low uint32
	for i := 0; i < trials; i++ {
		setup()
		time.Sleep(100 * time.Microsecond)
		if !armFall() {
			dut.Fail(name, "peer arm timeout")
			return false
		}
		act()
		fell, high, ok := readFall()
		if !ok {
			dut.Fail(name, "peer read timeout")
			return false
		}
		if fell {
			falls++
		}
		if !high {
			low++
		}
	}
	detail := "falls=" + dut.Utoa(falls) + "/" + dut.Utoa(trials) + "(exp " + dut.Utoa(want) + ") endLow=" + dut.Utoa(low)
	if falls != want || low != 0 {
		dut.Fail(name, detail)
		return false
	}
	dut.Pass(name, detail)
	return true
}

func runSuite() {
	println("# board=" + boardName)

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

	_ = setPeerOutputs(maskBoth, 0)

	// Checks 1 and 2: rising, falling, toggle counts, callback pin and level.
	dut.RunGroup("edges", func() {
		const (
			pulses    uint16 = 1000
			highTicks uint16 = 1600 // 100 us
			lowTicks  uint16 = 1600 // 100 us
		)
		cases := []struct {
			name      string
			mode      machine.PinChange
			want      int32
			checkLvl  bool
			wantHigh  bool
			alternate bool
		}{
			{"rising", machine.PinRising, 1000, true, true, false},
			{"falling", machine.PinFalling, 1000, true, false, false},
			{"toggle", machine.PinToggle, 2000, false, false, true},
		}
		for _, tc := range cases {
			_ = edge1Pin.SetInterrupt(0, nil)
			if !setPeerOutputs(maskOut1, 0) {
				dut.Fail(tc.name, "peer set timeout")
				continue
			}
			var count, badPin, badLvl atomic.Int32
			var nextHigh atomic.Bool
			nextHigh.Store(true)
			if err := edge1Pin.SetInterrupt(tc.mode, func(p machine.Pin) {
				count.Add(1)
				if p != edge1Pin {
					badPin.Add(1)
				}
				if tc.checkLvl {
					if p.Get() != tc.wantHigh {
						badLvl.Add(1)
					}
				} else if tc.alternate {
					want := nextHigh.Load()
					if p.Get() != want {
						badLvl.Add(1)
					}
					nextHigh.Store(!want)
				}
			}); err != nil {
				dut.Fail(tc.name, err.Error())
				continue
			}
			if !drivePulses(maskOut1, pulses, highTicks, lowTicks) {
				_ = edge1Pin.SetInterrupt(0, nil)
				dut.Fail(tc.name, "peer timeout")
				continue
			}
			time.Sleep(5 * time.Millisecond)
			_ = edge1Pin.SetInterrupt(0, nil)
			c, bp, bl := count.Load(), badPin.Load(), badLvl.Load()
			detail := "count=" + dut.Itoa64(int64(c)) + "(exp " + dut.Itoa64(int64(tc.want)) + ") badPin=" + dut.Itoa64(int64(bp)) + " badLvl=" + dut.Itoa64(int64(bl))
			if c == tc.want && bp == 0 && bl == 0 {
				dut.Pass(tc.name, detail)
			} else {
				dut.Fail(tc.name, detail)
			}
		}
	})

	// Check 3: SetInterrupt(0, nil) suppresses callbacks.
	dut.RunGroup("disable", func() {
		_ = setPeerOutputs(maskOut1, 0)
		var count atomic.Int32
		if err := edge1Pin.SetInterrupt(machine.PinRising, func(machine.Pin) {
			count.Add(1)
		}); err != nil {
			dut.Fail("disable", err.Error())
			return
		}
		if !drivePulses(maskOut1, 10, 1600, 1600) {
			_ = edge1Pin.SetInterrupt(0, nil)
			dut.Fail("disable", "peer timeout before disable")
			return
		}
		before := count.Load()
		if err := edge1Pin.SetInterrupt(0, nil); err != nil {
			dut.Fail("disable", err.Error())
			return
		}
		count.Store(0)
		if !drivePulses(maskOut1, 100, 1600, 1600) {
			dut.Fail("disable", "peer timeout after disable")
			return
		}
		time.Sleep(5 * time.Millisecond)
		after := count.Load()
		detail := "before=" + dut.Itoa64(int64(before)) + " after=" + dut.Itoa64(int64(after))
		if before == 10 && after == 0 {
			dut.Pass("disable", detail)
		} else {
			dut.Fail("disable", detail)
		}
	})

	// Check 4: calling SetInterrupt again on the same pin replaces the mode.
	dut.RunGroup("reconfig", func() {
		_ = edge1Pin.SetInterrupt(0, nil)
		_ = setPeerOutputs(maskOut1, 0)
		var count, badLvl atomic.Int32
		if err := edge1Pin.SetInterrupt(machine.PinRising, func(p machine.Pin) {
			count.Add(1)
			if !p.Get() {
				badLvl.Add(1)
			}
		}); err != nil {
			dut.Fail("reconfig", "rising: "+err.Error())
			return
		}
		if !drivePulses(maskOut1, 50, 1600, 1600) {
			_ = edge1Pin.SetInterrupt(0, nil)
			dut.Fail("reconfig", "peer timeout (rising)")
			return
		}
		cRise, bRise := count.Load(), badLvl.Load()

		count.Store(0)
		badLvl.Store(0)
		if err := edge1Pin.SetInterrupt(machine.PinFalling, func(p machine.Pin) {
			count.Add(1)
			if p.Get() {
				badLvl.Add(1)
			}
		}); err != nil {
			_ = edge1Pin.SetInterrupt(0, nil)
			dut.Fail("reconfig", "falling: "+err.Error())
			return
		}
		if !drivePulses(maskOut1, 50, 1600, 1600) {
			_ = edge1Pin.SetInterrupt(0, nil)
			dut.Fail("reconfig", "peer timeout (falling)")
			return
		}
		cFall, bFall := count.Load(), badLvl.Load()

		count.Store(0)
		if err := edge1Pin.SetInterrupt(machine.PinToggle, func(machine.Pin) {
			count.Add(1)
		}); err != nil {
			_ = edge1Pin.SetInterrupt(0, nil)
			dut.Fail("reconfig", "toggle: "+err.Error())
			return
		}
		if !drivePulses(maskOut1, 50, 1600, 1600) {
			_ = edge1Pin.SetInterrupt(0, nil)
			dut.Fail("reconfig", "peer timeout (toggle)")
			return
		}
		cTog := count.Load()
		_ = edge1Pin.SetInterrupt(0, nil)

		detail := "rise=" + dut.Itoa64(int64(cRise)) + " fall=" + dut.Itoa64(int64(cFall)) + " tog=" + dut.Itoa64(int64(cTog)) + " badLvl=" + dut.Itoa64(int64(bRise+bFall))
		if cRise == 50 && cFall == 50 && cTog == 100 && bRise == 0 && bFall == 0 {
			dut.Pass("reconfig", detail)
		} else {
			dut.Fail("reconfig", detail)
		}
	})

	// Check 5: two channels together are counted separately.
	dut.RunGroup("dual", func() {
		_ = edge1Pin.SetInterrupt(0, nil)
		_ = edge2Pin.SetInterrupt(0, nil)
		_ = setPeerOutputs(maskBoth, 0)
		var c1, c2, badPin atomic.Int32
		if err := edge1Pin.SetInterrupt(machine.PinRising, func(p machine.Pin) {
			c1.Add(1)
			if p != edge1Pin {
				badPin.Add(1)
			}
		}); err != nil {
			dut.Fail("dual", "edge1: "+err.Error())
			return
		}
		if err := edge2Pin.SetInterrupt(machine.PinFalling, func(p machine.Pin) {
			c2.Add(1)
			if p != edge2Pin {
				badPin.Add(1)
			}
		}); err != nil {
			_ = edge1Pin.SetInterrupt(0, nil)
			dut.Fail("dual", "edge2: "+err.Error())
			return
		}

		ok1 := drivePulses(maskOut1, 200, 1600, 1600)
		time.Sleep(5 * time.Millisecond)
		a1, a2 := c1.Load(), c2.Load()

		c1.Store(0)
		c2.Store(0)
		ok2 := drivePulses(maskOut2, 200, 1600, 1600)
		time.Sleep(5 * time.Millisecond)
		b1, b2 := c1.Load(), c2.Load()

		c1.Store(0)
		c2.Store(0)
		ok3 := drivePulses(maskBoth, 200, 1600, 1600)
		time.Sleep(5 * time.Millisecond)
		d1, d2 := c1.Load(), c2.Load()

		_ = edge1Pin.SetInterrupt(0, nil)
		_ = edge2Pin.SetInterrupt(0, nil)

		if !ok1 || !ok2 || !ok3 {
			dut.Fail("dual", "peer timeout")
			return
		}
		detail := "out1=" + dut.Itoa64(int64(a1)) + "/" + dut.Itoa64(int64(a2)) +
			" out2=" + dut.Itoa64(int64(b1)) + "/" + dut.Itoa64(int64(b2)) +
			" both=" + dut.Itoa64(int64(d1)) + "/" + dut.Itoa64(int64(d2)) +
			" badPin=" + dut.Itoa64(int64(badPin.Load()))
		if a1 == 200 && a2 == 0 && b1 == 0 && b2 == 200 && d1 == 200 && d2 == 200 && badPin.Load() == 0 {
			dut.Pass("dual", detail)
		} else {
			dut.Fail("dual", detail)
		}
	})

	// Check 6: shared interrupt channel conflict.
	dut.RunGroup("conflict", func() {
		if !hasConflict {
			dut.Skip("conflict", "board has no shared pin interrupt channels")
			return
		}
		_ = conflictOwner.SetInterrupt(0, nil)
		_ = conflictPin.SetInterrupt(0, nil)
		_ = setPeerOutputs(conflictMask, 0)
		conflictPin.Configure(machine.PinConfig{Mode: machine.PinInputPullup})

		var count atomic.Int32
		if err := conflictOwner.SetInterrupt(machine.PinRising, func(machine.Pin) {
			count.Add(1)
		}); err != nil {
			dut.Fail("conflict", "owner: "+err.Error())
			return
		}
		err := conflictPin.SetInterrupt(machine.PinRising, func(machine.Pin) {})
		if err != machine.ErrNoPinChangeChannel {
			_ = conflictOwner.SetInterrupt(0, nil)
			_ = conflictPin.SetInterrupt(0, nil)
			dut.Fail("conflict", "expected ErrNoPinChangeChannel")
			return
		}
		// Unsetting the conflicting pin must not steal or disable the owner.
		_ = conflictPin.SetInterrupt(0, nil)
		if !drivePulses(conflictMask, 10, 1600, 1600) {
			_ = conflictOwner.SetInterrupt(0, nil)
			dut.Fail("conflict", "peer timeout")
			return
		}
		time.Sleep(5 * time.Millisecond)
		if c := count.Load(); c != 10 {
			_ = conflictOwner.SetInterrupt(0, nil)
			dut.Fail("conflict", "owner count="+dut.Itoa64(int64(c))+"(exp 10) after unsetting conflicting pin")
			return
		}
		if err := conflictOwner.SetInterrupt(0, nil); err != nil {
			dut.Fail("conflict", "release owner: "+err.Error())
			return
		}
		if err := conflictPin.SetInterrupt(machine.PinRising, func(machine.Pin) {}); err != nil {
			dut.Fail("conflict", "handoff: "+err.Error())
			return
		}
		_ = conflictPin.SetInterrupt(0, nil)
		dut.Pass("conflict", "ErrNoPinChangeChannel, owner count=10, handoff ok")
	})

	// Check 7: edge to callback response latency.
	dut.RunGroup("latency", func() {
		_ = edge1Pin.SetInterrupt(0, nil)
		_ = setPeerOutputs(maskOut1, 0)
		respPin.Low()
		if err := edge1Pin.SetInterrupt(machine.PinRising, func(machine.Pin) {
			respPin.High()
		}); err != nil {
			dut.Fail("latency", err.Error())
			return
		}

		const trials = 20
		var (
			minT uint32 = 0xFFFFFFFF
			maxT uint32
			sumT uint64
			okN  uint32
		)
		for i := 0; i < trials; i++ {
			respPin.Low()
			time.Sleep(time.Millisecond)
			ticks, ok := measureLatency(50)
			if !ok {
				continue
			}
			okN++
			if ticks < minT {
				minT = ticks
			}
			if ticks > maxT {
				maxT = ticks
			}
			sumT += uint64(ticks)
		}
		_ = edge1Pin.SetInterrupt(0, nil)
		respPin.Low()

		if okN == 0 {
			dut.Fail("latency", "no peer responses (check response wire)")
			return
		}
		avgT := uint32(sumT / uint64(okN))
		detail := "ok=" + dut.Utoa(okN) + "/" + dut.Utoa(trials) +
			" min=" + formatTicksUS(minT) +
			" avg=" + formatTicksUS(avgT) +
			" max=" + formatTicksUS(maxT) +
			" (" + dut.Utoa(avgT) + " ticks)"
		if okN == trials {
			dut.Pass("latency", detail)
		} else {
			dut.Fail("latency", detail)
		}
	})

	// Check 8: shrink pulse width until counts miss.
	dut.RunGroup("shortpulse", func() {
		_ = edge1Pin.SetInterrupt(0, nil)
		_ = setPeerOutputs(maskOut1, 0)
		var count atomic.Int32
		if err := edge1Pin.SetInterrupt(machine.PinRising, func(machine.Pin) {
			count.Add(1)
		}); err != nil {
			dut.Fail("shortpulse", err.Error())
			return
		}

		widths := []uint16{1600, 800, 160, 80, 32, 16, 8, 4, 2, 1}
		const pulses uint16 = 100
		const lowTicks uint16 = 1600 // 100 us between pulses
		var (
			shortestOK uint16
			firstFail  uint16
			failCount  int32
		)
		for _, w := range widths {
			count.Store(0)
			if !drivePulses(maskOut1, pulses, w, lowTicks) {
				_ = edge1Pin.SetInterrupt(0, nil)
				dut.Fail("shortpulse", "peer timeout at "+dut.Utoa(uint32(w))+" ticks")
				return
			}
			time.Sleep(2 * time.Millisecond)
			got := count.Load()
			if got == int32(pulses) {
				shortestOK = w
			} else {
				firstFail = w
				failCount = got
				break
			}
		}
		_ = edge1Pin.SetInterrupt(0, nil)

		if shortestOK == 0 {
			dut.Fail("shortpulse", "missed even at 100.0us got="+dut.Itoa64(int64(failCount)))
			return
		}
		detail := "shortest=" + formatTicksUS(uint32(shortestOK)) + " (" + dut.Utoa(uint32(shortestOK)) + " ticks)"
		if firstFail != 0 {
			detail += " failed=" + formatTicksUS(uint32(firstFail)) + "(got " + dut.Itoa64(int64(failCount)) + "/100)"
		} else {
			detail += " all widths 100/100"
		}
		if shortestOK <= 160 {
			dut.Pass("shortpulse", detail)
		} else {
			dut.Fail("shortpulse", detail)
		}
	})

	// Check 9: 1000 pulses while receiving UART bytes and printing to console.
	dut.RunGroup("load", func() {
		_ = edge1Pin.SetInterrupt(0, nil)
		_ = setPeerOutputs(maskOut1, 0)
		var count atomic.Int32
		if err := edge1Pin.SetInterrupt(machine.PinRising, func(machine.Pin) {
			count.Add(1)
		}); err != nil {
			dut.Fail("load", err.Error())
			return
		}

		const (
			pulses    uint16 = 1000
			highTicks uint16 = 1600 // 100 us
			lowTicks  uint16 = 1600 // 100 us
			txEvery   uint16 = 5    // 200 UART bytes across 200 ms
			wantUART  uint32 = uint32(pulses / txEvery)
		)
		dut.DrainLink()
		dut.Cmd('G').Byte(maskOut1).U16(pulses).U16(highTicks).U16(lowTicks).U16(txEvery)
		dut.Send()

		deadline := time.Now().Add(2 * time.Second)
		nextPrint := time.Now()
		var rxCount, printCount uint32
		done := false
		for time.Now().Before(deadline) {
			for dut.Link.Buffered() > 0 {
				b, err := dut.Link.ReadByte()
				if err != nil {
					break
				}
				if b == 'x' {
					rxCount++
				} else if b == 'G' {
					done = true
					break
				}
			}
			if done {
				break
			}
			if !time.Now().Before(nextPrint) {
				printCount++
				println("# load " + dut.Utoa(printCount) + " gpio=" + dut.Itoa64(int64(count.Load())) + " uart=" + dut.Utoa(rxCount))
				nextPrint = time.Now().Add(15 * time.Millisecond)
			}
		}
		time.Sleep(5 * time.Millisecond)
		_ = edge1Pin.SetInterrupt(0, nil)

		got := count.Load()
		detail := "gpio=" + dut.Itoa64(int64(got)) + "/1000 uart=" + dut.Utoa(rxCount) + "/" + dut.Utoa(wantUART) + " prints=" + dut.Utoa(printCount)
		if done && got == int32(pulses) && rxCount == wantUART {
			dut.Pass("load", detail)
		} else {
			dut.Fail("load", detail)
		}
	})

	// Check 10: Configure after SetInterrupt, re-arming, and channel ownership.
	dut.RunGroup("configure", func() {
		pin, mask := edge1Pin, uint8(maskOut1)
		if hasConflict {
			pin, mask = conflictOwner, conflictMask
		}
		_ = pin.SetInterrupt(0, nil)
		_ = setPeerOutputs(mask, 0)
		var count atomic.Int32
		cb := func(machine.Pin) { count.Add(1) }
		if err := pin.SetInterrupt(machine.PinRising, cb); err != nil {
			dut.Fail("configure", err.Error())
			return
		}
		ok1 := drivePulses(mask, 10, 1600, 1600)
		time.Sleep(5 * time.Millisecond)
		armed := count.Load()

		pin.Configure(machine.PinConfig{Mode: machine.PinInput})
		count.Store(0)
		ok2 := drivePulses(mask, 10, 1600, 1600)
		time.Sleep(5 * time.Millisecond)
		afterCfg := count.Load()

		ownErr := "skipped"
		ownOK := true
		if hasConflict {
			conflictPin.Configure(machine.PinConfig{Mode: machine.PinInputPullup})
			err := conflictPin.SetInterrupt(machine.PinRising, func(machine.Pin) {})
			ownOK = err == machine.ErrNoPinChangeChannel
			ownErr = dut.ErrText(err)
			if !ownOK {
				_ = conflictPin.SetInterrupt(0, nil)
			}
		}

		count.Store(0)
		rearmErr := pin.SetInterrupt(machine.PinRising, cb)
		ok3 := drivePulses(mask, 10, 1600, 1600)
		time.Sleep(5 * time.Millisecond)
		rearmed := count.Load()
		_ = pin.SetInterrupt(0, nil)

		if !ok1 || !ok2 || !ok3 {
			dut.Fail("configure", "peer timeout")
			return
		}
		wantAfter := int32(10)
		if configureStopsIRQ {
			wantAfter = 0
		}
		detail := "armed=" + dut.Itoa64(int64(armed)) +
			" afterConfigure=" + dut.Itoa64(int64(afterCfg)) + "(exp " + dut.Itoa64(int64(wantAfter)) + ")" +
			" otherPin=" + ownErr +
			" rearmed=" + dut.Itoa64(int64(rearmed))
		if armed == 10 && afterCfg == wantAfter && ownOK && rearmErr == nil && rearmed == 10 {
			dut.Pass("configure", detail)
		} else {
			dut.Fail("configure", detail)
		}
	})

	// Check 11: reconfiguring the control UART keeps pin interrupts linked.
	dut.RunGroup("uartreconf", func() {
		_ = edge1Pin.SetInterrupt(0, nil)
		_ = edge2Pin.SetInterrupt(0, nil)
		_ = setPeerOutputs(maskBoth, 0)
		var c1, c2 atomic.Int32
		if err := edge1Pin.SetInterrupt(machine.PinRising, func(machine.Pin) { c1.Add(1) }); err != nil {
			dut.Fail("uartreconf", "edge1: "+err.Error())
			return
		}
		if err := edge2Pin.SetInterrupt(machine.PinRising, func(machine.Pin) { c2.Add(1) }); err != nil {
			_ = edge1Pin.SetInterrupt(0, nil)
			dut.Fail("uartreconf", "edge2: "+err.Error())
			return
		}
		dut.ConfigureLink(dut.CtrlBaud)
		pingOK := dut.PingPeer()
		ok := drivePulses(maskBoth, 100, 1600, 1600)
		time.Sleep(5 * time.Millisecond)
		a, b := c1.Load(), c2.Load()
		_ = edge1Pin.SetInterrupt(0, nil)
		_ = edge2Pin.SetInterrupt(0, nil)
		detail := "ping=" + dut.Btoa(pingOK) + " edge1=" + dut.Itoa64(int64(a)) + "/100 edge2=" + dut.Itoa64(int64(b)) + "/100"
		if pingOK && ok && a == 100 && b == 100 {
			dut.Pass("uartreconf", detail)
		} else {
			dut.Fail("uartreconf", detail)
		}
	})

	// Check 12: shrink the gap between pulses until edges are lost.
	// The period is timed on the DUT as 1000 pulses minus 1 pulse.
	dut.RunGroup("rate", func() {
		_ = edge1Pin.SetInterrupt(0, nil)
		_ = setPeerOutputs(maskOut1, 0)
		var count atomic.Int32
		if err := edge1Pin.SetInterrupt(machine.PinRising, func(machine.Pin) {
			count.Add(1)
		}); err != nil {
			dut.Fail("rate", err.Error())
			return
		}
		const (
			pulses    uint16 = 1000
			highTicks uint16 = 16 // 1 us
		)
		gaps := []uint16{1600, 800, 320, 160, 80, 48, 32, 16, 8, 1}
		var (
			bestNS    int64
			failNS    int64
			failCount int32
		)
		for _, g := range gaps {
			t0 := time.Now()
			ok1 := drivePulses(maskOut1, 1, highTicks, g)
			time.Sleep(2 * time.Millisecond)
			count.Store(0)
			t1 := time.Now()
			ok2 := drivePulses(maskOut1, pulses, highTicks, g)
			t2 := time.Now()
			time.Sleep(2 * time.Millisecond)
			got := count.Load()
			if !ok1 || !ok2 {
				_ = edge1Pin.SetInterrupt(0, nil)
				dut.Fail("rate", "peer timeout at gap "+dut.Utoa(uint32(g))+" ticks")
				return
			}
			periodNS := (t2.Sub(t1) - t1.Sub(t0) + 2*time.Millisecond).Nanoseconds() / int64(pulses-1)
			if got != int32(pulses) {
				failNS = periodNS
				failCount = got
				break
			}
			bestNS = periodNS
		}
		_ = edge1Pin.SetInterrupt(0, nil)
		if bestNS == 0 {
			dut.Fail("rate", "lost edges at the longest period got="+dut.Itoa64(int64(failCount)))
			return
		}
		detail := "shortest period=" + dut.Itoa64(bestNS) + "ns"
		if failNS != 0 {
			detail += " failed=" + dut.Itoa64(failNS) + "ns(got " + dut.Itoa64(int64(failCount)) + "/1000)"
		} else {
			detail += " all 1000/1000, peer limited"
		}
		// 50 us is 20 kHz, well above typical button and encoder rates.
		if bestNS <= 50000 {
			dut.Pass("rate", detail)
		} else {
			dut.Fail("rate", detail)
		}
	})

	// Check 13: a callback that unsets its own interrupt fires once.
	dut.RunGroup("selfdisable", func() {
		_ = edge1Pin.SetInterrupt(0, nil)
		_ = setPeerOutputs(maskOut1, 0)
		var count atomic.Int32
		oneShot := func(p machine.Pin) {
			count.Add(1)
			_ = p.SetInterrupt(0, nil)
		}
		var shots [2]int32
		for i := range shots {
			count.Store(0)
			if err := edge1Pin.SetInterrupt(machine.PinRising, oneShot); err != nil {
				dut.Fail("selfdisable", err.Error())
				return
			}
			if !drivePulses(maskOut1, 10, 1600, 1600) {
				_ = edge1Pin.SetInterrupt(0, nil)
				dut.Fail("selfdisable", "peer timeout")
				return
			}
			time.Sleep(5 * time.Millisecond)
			shots[i] = count.Load()
		}
		count.Store(0)
		if err := edge1Pin.SetInterrupt(machine.PinRising, func(machine.Pin) { count.Add(1) }); err != nil {
			dut.Fail("selfdisable", "rearm: "+err.Error())
			return
		}
		ok := drivePulses(maskOut1, 10, 1600, 1600)
		time.Sleep(5 * time.Millisecond)
		after := count.Load()
		_ = edge1Pin.SetInterrupt(0, nil)
		detail := "shots=" + dut.Itoa64(int64(shots[0])) + "," + dut.Itoa64(int64(shots[1])) + " rearmed=" + dut.Itoa64(int64(after))
		if ok && shots[0] == 1 && shots[1] == 1 && after == 10 {
			dut.Pass("selfdisable", detail)
		} else {
			dut.Fail("selfdisable", detail)
		}
	})

	// Check 14: Configure does not pull a high pin low.
	dut.RunGroup("glitch", func() {
		output := machine.PinConfig{Mode: machine.PinOutput}
		driveHigh := func() {
			respPin.Configure(output)
			respPin.High()
		}
		defer func() {
			respPin.Configure(output)
			respPin.Low()
		}()

		// The peer must see a real pulse, or the other results mean nothing.
		if !checkFalls("glitch-pulse", 100, driveHigh, func() {
			// The AVR peer needs more than one 62.5 ns clock to latch an edge.
			for i := 0; i < 16; i++ {
				respPin.Low()
			}
			respPin.High()
		}) {
			return
		}
		checkFalls("glitch-output", 0, driveHigh, func() {
			respPin.Configure(output)
		})
		if !hasPadHold {
			dut.Skip("glitch-hold", "chip has no pad isolation")
			return
		}
		checkFalls("glitch-hold", 0, func() { holdHigh(respPin) }, func() {
			respPin.Configure(machine.PinConfig{Mode: machine.PinInputPullup})
		})
	})
}
