//go:build tinygo

// DUT firmware for the PWM hardware test. Runs tests against an ATmega328P
// peer wired over UART (control) and Timer1 ICP1 (PWM input).
package main

import (
	"machine"
	"time"

	"github.com/tinygo-org/tinypass/internal/dut"
)

type pwmPeripheral interface {
	Configure(machine.PWMConfig) error
	Top() uint32
	Channel(machine.Pin) (uint8, error)
	Set(uint8, uint32)
	SetInverting(uint8, bool)
}

// Peer Timer1 runs at 16 MHz (16 ticks per microsecond).
const peerTicksPerUS = 16

func main() {
	dut.ConfigureLink(dut.CtrlBaud)
	markerPin.Configure(machine.PinConfig{Mode: machine.PinOutput})
	markerPin.Low()

	for {
		cmd := dut.WaitStart('g', '2')
		runSuite(cmd == '2')
		println("DONE")
	}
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
	dut.DrainLink()
	dut.WriteLinkByte('M')
	dut.PutU16(windowMs)
}

func finishMeasure(windowMs uint16) (measurement, bool) {
	var buf [22]byte
	timeout := time.Duration(windowMs)*time.Millisecond + 500*time.Millisecond
	if !dut.ReadLinkBytes(buf[:], timeout) || buf[0] != 'M' {
		return measurement{}, false
	}
	return measurement{
		edges:     dut.GetU32(buf[1:5]),
		period:    dut.GetU32(buf[5:9]),
		high:      dut.GetU32(buf[9:13]),
		minPeriod: dut.GetU32(buf[13:17]),
		maxPeriod: dut.GetU32(buf[17:21]),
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

	const period1kHz uint64 = 1_000_000
	ch, err := configurePWM(pwm, pin, period1kHz)
	if err != nil {
		dut.Fail("configure", err.Error())
		return
	}

	dut.RunGroup("duty", func() {
		top := pwm.Top()
		for _, pct := range []uint32{25, 50, 75} {
			pwm.Set(ch, top*pct/100)
			time.Sleep(10 * time.Millisecond)
			m, ok := measure(50)
			name := "duty-" + dut.Utoa(pct)
			if !ok {
				dut.Fail(name, "peer timeout")
				continue
			}
			expP := expectedTicks(period1kHz)
			expH := expP * pct / 100
			detail := "period=" + dut.Utoa(m.period) + "(exp " + dut.Utoa(expP) + ") high=" + dut.Utoa(m.high) + "(exp " + dut.Utoa(expH) + ") edges=" + dut.Utoa(m.edges)
			if m.edges >= 4 && absDiff(m.period, expP) <= tolerance(expP) && absDiff(m.high, expH) <= tolerance(expP) {
				dut.Pass(name, detail)
			} else {
				dut.Fail(name, detail)
			}
		}
	})

	dut.RunGroup("extremes", func() {
		top := pwm.Top()
		pwm.Set(ch, 0)
		time.Sleep(10 * time.Millisecond)
		if m, ok := measure(150); !ok {
			dut.Fail("duty-0", "peer timeout")
		} else if m.edges == 0 && m.level == 0 {
			dut.Pass("duty-0", "edges=0 level=0")
		} else {
			dut.Fail("duty-0", "edges="+dut.Utoa(m.edges)+" level="+dut.Utoa(uint32(m.level)))
		}

		pwm.Set(ch, top)
		time.Sleep(10 * time.Millisecond)
		if m, ok := measure(150); !ok {
			dut.Fail("duty-100", "peer timeout")
		} else if m.edges == 0 && m.level == 1 {
			dut.Pass("duty-100", "edges=0 level=1")
		} else {
			dut.Fail("duty-100", "edges="+dut.Utoa(m.edges)+" level="+dut.Utoa(uint32(m.level)))
		}
	})

	dut.RunGroup("inverting", func() {
		top := pwm.Top()
		pwm.SetInverting(ch, true)

		pwm.Set(ch, top/4)
		time.Sleep(10 * time.Millisecond)
		expP := expectedTicks(period1kHz)
		expH := expP * 3 / 4
		if m, ok := measure(50); !ok {
			dut.Fail("inv-25", "peer timeout")
		} else if m.edges >= 4 && absDiff(m.period, expP) <= tolerance(expP) && absDiff(m.high, expH) <= tolerance(expP) {
			dut.Pass("inv-25", "period="+dut.Utoa(m.period)+" high="+dut.Utoa(m.high)+"(exp "+dut.Utoa(expH)+")")
		} else {
			dut.Fail("inv-25", "period="+dut.Utoa(m.period)+" high="+dut.Utoa(m.high)+"(exp "+dut.Utoa(expH)+") edges="+dut.Utoa(m.edges))
		}

		pwm.Set(ch, 0)
		time.Sleep(10 * time.Millisecond)
		if m, ok := measure(150); !ok {
			dut.Fail("inv-0", "peer timeout")
		} else if m.edges == 0 && m.level == 1 {
			dut.Pass("inv-0", "edges=0 level=1")
		} else {
			dut.Fail("inv-0", "edges="+dut.Utoa(m.edges)+" level="+dut.Utoa(uint32(m.level)))
		}

		pwm.Set(ch, top)
		time.Sleep(10 * time.Millisecond)
		if m, ok := measure(150); !ok {
			dut.Fail("inv-100", "peer timeout")
		} else if m.edges == 0 && m.level == 0 {
			dut.Pass("inv-100", "edges=0 level=0")
		} else {
			dut.Fail("inv-100", "edges="+dut.Utoa(m.edges)+" level="+dut.Utoa(uint32(m.level)))
		}

		pwm.SetInverting(ch, false)
	})

	dut.RunGroup("freqs", func() {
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
				dut.Fail("freq-"+tc.name, err.Error())
				continue
			}
			pwm.Set(ch, pwm.Top()/2)
			time.Sleep(25 * time.Millisecond)
			m, ok := measure(tc.windowMs)
			if !ok {
				dut.Fail("freq-"+tc.name, "peer timeout")
				continue
			}
			expP := expectedTicks(tc.periodNS)
			expH := expP / 2
			detail := "period=" + dut.Utoa(m.period) + "(exp " + dut.Utoa(expP) + ") high=" + dut.Utoa(m.high) + "(exp " + dut.Utoa(expH) + ") edges=" + dut.Utoa(m.edges)
			if m.edges >= 4 && absDiff(m.period, expP) <= tolerance(expP) && absDiff(m.high, expH) <= tolerance(expP) {
				dut.Pass("freq-"+tc.name, detail)
			} else {
				dut.Fail("freq-"+tc.name, detail)
			}
		}
	})

	dut.RunGroup("setperiod", func() {
		sp, ok := pwm.(interface{ SetPeriod(uint64) error })
		if !ok {
			dut.Skip("setperiod", "driver has no SetPeriod")
			return
		}
		var err error
		ch, err = configurePWM(pwm, pin, period1kHz)
		if err != nil {
			dut.Fail("setperiod", err.Error())
			return
		}
		pwm.Set(ch, pwm.Top()/2)
		time.Sleep(10 * time.Millisecond)

		startMeasure(80)
		time.Sleep(20 * time.Millisecond)
		const period2kHz uint64 = 500_000
		if err := sp.SetPeriod(period2kHz); err != nil {
			_, _ = finishMeasure(80)
			dut.Fail("setperiod", err.Error())
			return
		}
		pwm.Set(ch, pwm.Top()/2)
		m, ok := finishMeasure(80)
		if !ok {
			dut.Fail("setperiod", "peer timeout")
			return
		}
		expP := expectedTicks(period2kHz)
		expH := expP / 2
		detail := "period=" + dut.Utoa(m.period) + "(exp " + dut.Utoa(expP) + ") high=" + dut.Utoa(m.high) + "(exp " + dut.Utoa(expH) + ") min=" + dut.Utoa(m.minPeriod) + " max=" + dut.Utoa(m.maxPeriod)
		if m.edges >= 8 && absDiff(m.period, expP) <= tolerance(expP) && absDiff(m.high, expH) <= tolerance(expP) {
			dut.Pass("setperiod", detail)
		} else {
			dut.Fail("setperiod", detail)
		}
	})

	dut.RunGroup("latency", func() {
		var err error
		ch, err = configurePWM(pwm, pin, period1kHz)
		if err != nil {
			dut.Fail("latency", err.Error())
			return
		}
		top := pwm.Top()
		pwm.Set(ch, top/4)
		markerPin.Low()
		time.Sleep(10 * time.Millisecond)

		targetHigh := expectedTicks(period1kHz) * 3 / 4
		dut.DrainLink()
		dut.WriteLinkByte('L')
		dut.PutU32(targetHigh)
		dut.PutU16(100)

		time.Sleep(5 * time.Millisecond)
		markerPin.High()
		pwm.Set(ch, top*3/4)
		time.Sleep(2 * time.Millisecond)
		markerPin.Low()

		var buf [8]byte
		if !dut.ReadLinkBytes(buf[:], 500*time.Millisecond) || buf[0] != 'L' {
			dut.Fail("latency", "peer timeout")
			return
		}
		periods := dut.GetU16(buf[1:3])
		gotHigh := dut.GetU32(buf[3:7])
		ok := buf[7] != 0
		detail := "periods=" + dut.Utoa(uint32(periods)) + " high=" + dut.Utoa(gotHigh) + "(exp " + dut.Utoa(targetHigh) + ")"
		if ok {
			dut.Pass("latency", detail)
		} else {
			dut.Fail("latency", detail)
		}
	})
}
