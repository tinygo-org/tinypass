//go:build tinygo

// DUT firmware for the PWM hardware test. Runs tests against an ATmega328P
// peer wired over UART (control) and Timer1 ICP1 (PWM input).
package main

import (
	"machine"
	"time"
)

type pwmPeripheral interface {
	Configure(machine.PWMConfig) error
	Top() uint32
	Channel(machine.Pin) (uint8, error)
	Set(uint8, uint32)
	SetInverting(uint8, bool)
}

const (
	ctrlBaud = 115200
	// Peer Timer1 runs at 16 MHz (16 ticks per microsecond).
	peerTicksPerUS = 16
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

func main() {
	link.Configure(linkPins(machine.UARTConfig{BaudRate: ctrlBaud}))
	markerPin.Configure(machine.PinConfig{Mode: machine.PinOutput})
	markerPin.Low()

	for {
		cmd := waitStart()
		runSuite(cmd == '2')
		println("DONE")
	}
}

func waitStart() byte {
	next := time.Now()
	for {
		if b, err := machine.Serial.ReadByte(); err == nil {
			if b == 'g' || b == '2' {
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

type measurement struct {
	edges     uint32
	period    uint32
	high      uint32
	minPeriod uint32
	maxPeriod uint32
	level     uint8
}

func startMeasure(windowMs uint16) {
	drainLink()
	link.WriteByte('M')
	putU16(windowMs)
}

func finishMeasure(windowMs uint16) (measurement, bool) {
	var buf [22]byte
	timeout := time.Duration(windowMs)*time.Millisecond + 500*time.Millisecond
	if !readLinkBytes(buf[:], timeout) || buf[0] != 'M' {
		return measurement{}, false
	}
	return measurement{
		edges:     getU32(buf[1:5]),
		period:    getU32(buf[5:9]),
		high:      getU32(buf[9:13]),
		minPeriod: getU32(buf[13:17]),
		maxPeriod: getU32(buf[17:21]),
		level:     buf[21],
	}, true
}

func measure(windowMs uint16) (measurement, bool) {
	startMeasure(windowMs)
	return finishMeasure(windowMs)
}

func absDiff(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

func expectedTicks(periodNS uint64) uint32 {
	return uint32((periodNS * peerTicksPerUS) / 1000)
}

func tolerance(expected uint32) uint32 {
	tol := expected / 100
	if tol < 16 {
		tol = 16
	}
	return tol
}

func configurePWM(pwm pwmPeripheral, pin machine.Pin, periodNS uint64) (uint8, error) {
	if err := pwm.Configure(machine.PWMConfig{Period: periodNS}); err != nil {
		return 0, err
	}
	return pwm.Channel(pin)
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

func runSuite(useSecondary bool) {
	pwm := pwmPrimary
	pin := pwmPrimaryPin
	label := pwmPrimaryName
	if useSecondary {
		pwm = pwmSecondary
		pin = pwmSecondaryPin
		label = pwmSecondaryName
	}
	println("# pwm=" + label)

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

	const period1kHz uint64 = 1_000_000
	ch, err := configurePWM(pwm, pin, period1kHz)
	if err != nil {
		fail("configure", err.Error())
		return
	}

	runGroup("duty", func() {
		top := pwm.Top()
		for _, pct := range []uint32{25, 50, 75} {
			pwm.Set(ch, top*pct/100)
			time.Sleep(10 * time.Millisecond)
			m, ok := measure(50)
			name := "duty-" + utoa(pct)
			if !ok {
				fail(name, "peer timeout")
				continue
			}
			expP := expectedTicks(period1kHz)
			expH := expP * pct / 100
			detail := "period=" + utoa(m.period) + "(exp " + utoa(expP) + ") high=" + utoa(m.high) + "(exp " + utoa(expH) + ") edges=" + utoa(m.edges)
			if m.edges >= 4 && absDiff(m.period, expP) <= tolerance(expP) && absDiff(m.high, expH) <= tolerance(expP) {
				pass(name, detail)
			} else {
				fail(name, detail)
			}
		}
	})

	runGroup("extremes", func() {
		top := pwm.Top()
		pwm.Set(ch, 0)
		time.Sleep(10 * time.Millisecond)
		if m, ok := measure(150); !ok {
			fail("duty-0", "peer timeout")
		} else if m.edges == 0 && m.level == 0 {
			pass("duty-0", "edges=0 level=0")
		} else {
			fail("duty-0", "edges="+utoa(m.edges)+" level="+utoa(uint32(m.level)))
		}

		pwm.Set(ch, top)
		time.Sleep(10 * time.Millisecond)
		if m, ok := measure(150); !ok {
			fail("duty-100", "peer timeout")
		} else if m.edges == 0 && m.level == 1 {
			pass("duty-100", "edges=0 level=1")
		} else {
			fail("duty-100", "edges="+utoa(m.edges)+" level="+utoa(uint32(m.level)))
		}
	})

	runGroup("inverting", func() {
		top := pwm.Top()
		pwm.SetInverting(ch, true)

		pwm.Set(ch, top/4)
		time.Sleep(10 * time.Millisecond)
		expP := expectedTicks(period1kHz)
		expH := expP * 3 / 4
		if m, ok := measure(50); !ok {
			fail("inv-25", "peer timeout")
		} else if m.edges >= 4 && absDiff(m.period, expP) <= tolerance(expP) && absDiff(m.high, expH) <= tolerance(expP) {
			pass("inv-25", "period="+utoa(m.period)+" high="+utoa(m.high)+"(exp "+utoa(expH)+")")
		} else {
			fail("inv-25", "period="+utoa(m.period)+" high="+utoa(m.high)+"(exp "+utoa(expH)+") edges="+utoa(m.edges))
		}

		pwm.Set(ch, 0)
		time.Sleep(10 * time.Millisecond)
		if m, ok := measure(150); !ok {
			fail("inv-0", "peer timeout")
		} else if m.edges == 0 && m.level == 1 {
			pass("inv-0", "edges=0 level=1")
		} else {
			fail("inv-0", "edges="+utoa(m.edges)+" level="+utoa(uint32(m.level)))
		}

		pwm.Set(ch, top)
		time.Sleep(10 * time.Millisecond)
		if m, ok := measure(150); !ok {
			fail("inv-100", "peer timeout")
		} else if m.edges == 0 && m.level == 0 {
			pass("inv-100", "edges=0 level=0")
		} else {
			fail("inv-100", "edges="+utoa(m.edges)+" level="+utoa(uint32(m.level)))
		}

		pwm.SetInverting(ch, false)
	})

	runGroup("freqs", func() {
		tests := []struct {
			name     string
			periodNS uint64
			windowMs uint16
		}{
			{"50hz", 20_000_000, 150},
			{"1khz", 1_000_000, 50},
			{"100khz", 10_000, 20},
		}
		for _, tc := range tests {
			var err error
			ch, err = configurePWM(pwm, pin, tc.periodNS)
			if err != nil {
				fail("freq-"+tc.name, err.Error())
				continue
			}
			pwm.Set(ch, pwm.Top()/2)
			time.Sleep(25 * time.Millisecond)
			m, ok := measure(tc.windowMs)
			if !ok {
				fail("freq-"+tc.name, "peer timeout")
				continue
			}
			expP := expectedTicks(tc.periodNS)
			expH := expP / 2
			detail := "period=" + utoa(m.period) + "(exp " + utoa(expP) + ") high=" + utoa(m.high) + "(exp " + utoa(expH) + ") edges=" + utoa(m.edges)
			if m.edges >= 4 && absDiff(m.period, expP) <= tolerance(expP) && absDiff(m.high, expH) <= tolerance(expP) {
				pass("freq-"+tc.name, detail)
			} else {
				fail("freq-"+tc.name, detail)
			}
		}
	})

	runGroup("setperiod", func() {
		sp, ok := pwm.(interface{ SetPeriod(uint64) error })
		if !ok {
			skip("setperiod", "driver has no SetPeriod")
			return
		}
		var err error
		ch, err = configurePWM(pwm, pin, period1kHz)
		if err != nil {
			fail("setperiod", err.Error())
			return
		}
		pwm.Set(ch, pwm.Top()/2)
		time.Sleep(10 * time.Millisecond)

		startMeasure(80)
		time.Sleep(20 * time.Millisecond)
		const period2kHz uint64 = 500_000
		if err := sp.SetPeriod(period2kHz); err != nil {
			_, _ = finishMeasure(80)
			fail("setperiod", err.Error())
			return
		}
		pwm.Set(ch, pwm.Top()/2)
		m, ok := finishMeasure(80)
		if !ok {
			fail("setperiod", "peer timeout")
			return
		}
		expP := expectedTicks(period2kHz)
		expH := expP / 2
		detail := "period=" + utoa(m.period) + "(exp " + utoa(expP) + ") high=" + utoa(m.high) + "(exp " + utoa(expH) + ") min=" + utoa(m.minPeriod) + " max=" + utoa(m.maxPeriod)
		if m.edges >= 8 && absDiff(m.period, expP) <= tolerance(expP) && absDiff(m.high, expH) <= tolerance(expP) {
			pass("setperiod", detail)
		} else {
			fail("setperiod", detail)
		}
	})

	runGroup("latency", func() {
		var err error
		ch, err = configurePWM(pwm, pin, period1kHz)
		if err != nil {
			fail("latency", err.Error())
			return
		}
		top := pwm.Top()
		pwm.Set(ch, top/4)
		markerPin.Low()
		time.Sleep(10 * time.Millisecond)

		targetHigh := expectedTicks(period1kHz) * 3 / 4
		drainLink()
		link.WriteByte('L')
		putU32(targetHigh)
		putU16(100)

		time.Sleep(5 * time.Millisecond)
		markerPin.High()
		pwm.Set(ch, top*3/4)
		time.Sleep(2 * time.Millisecond)
		markerPin.Low()

		var buf [8]byte
		if !readLinkBytes(buf[:], 500*time.Millisecond) || buf[0] != 'L' {
			fail("latency", "peer timeout")
			return
		}
		periods := getU16(buf[1:3])
		gotHigh := getU32(buf[3:7])
		ok := buf[7] != 0
		detail := "periods=" + utoa(uint32(periods)) + " high=" + utoa(gotHigh) + "(exp " + utoa(targetHigh) + ")"
		if ok {
			pass("latency", detail)
		} else {
			fail("latency", detail)
		}
	})
}
