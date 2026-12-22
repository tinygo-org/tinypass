// Command adccheck is the host side of the ADC hardware test. It sets voltages
// on the peer and reads them on the device under test, both over USB serial.
//
//	go run ./adccheck -port <dut-port> -peer-port <peer-port> [-rc-tau 10ms]
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"go.bug.st/serial"
)

const fullScale = 65535

const (
	chRef = 0
	chSig = 1
	chHiZ = 2
)

type board struct {
	name  string
	port  serial.Port
	lines chan string
}

func open(name, path string) (*board, error) {
	p, err := serial.Open(path, &serial.Mode{BaudRate: 115200})
	if err != nil {
		return nil, err
	}
	p.ResetInputBuffer()
	b := &board{name: name, port: p, lines: make(chan string, 16)}
	go func() {
		sc := bufio.NewScanner(p)
		for sc.Scan() {
			b.lines <- strings.TrimSpace(sc.Text())
		}
		close(b.lines)
	}()
	return b, nil
}

func (b *board) drain() {
	for {
		select {
		case <-b.lines:
		default:
			return
		}
	}
}

func (b *board) cmd(line string) ([]string, error) {
	b.drain()
	if _, err := b.port.Write([]byte(line + "\n")); err != nil {
		return nil, err
	}
	timeout := time.After(5 * time.Second)
	for {
		select {
		case l, ok := <-b.lines:
			if !ok {
				return nil, fmt.Errorf("%s: port closed", b.name)
			}
			if l == "" {
				continue
			}
			f := strings.Fields(l)
			if f[0] == "ERR" {
				return nil, fmt.Errorf("%s: %s: %s", b.name, line, l)
			}
			return f, nil
		case <-timeout:
			return nil, fmt.Errorf("%s: no reply to %q", b.name, line)
		}
	}
}

// ping retries because opening the port resets an Uno R3 into its bootloader.
func (b *board) ping(wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		b.drain()
		b.port.Write([]byte("P\n"))
		select {
		case l := <-b.lines:
			if l == "PONG" {
				return nil
			}
		case <-time.After(500 * time.Millisecond):
		}
	}
	return fmt.Errorf("%s: no PONG", b.name)
}

type stats struct {
	n          int
	mean, sd   float64
	minV, maxV int
}

func (b *board) read(f []string) (stats, error) {
	if len(f) != 6 || f[0] != "V" {
		return stats{}, fmt.Errorf("%s: bad reply %q", b.name, strings.Join(f, " "))
	}
	var v [5]float64
	for i := range v {
		x, err := strconv.ParseUint(f[i+1], 10, 64)
		if err != nil {
			return stats{}, err
		}
		v[i] = float64(x)
	}
	n := v[0]
	mean := v[1] / n
	return stats{n: int(n), mean: mean, sd: math.Sqrt(math.Max(0, v[4]/n-mean*mean)), minV: int(v[2]), maxV: int(v[3])}, nil
}

func (b *board) measure(ch, n int) (stats, error) {
	f, err := b.cmd(fmt.Sprintf("M %d %d", ch, n))
	if err != nil {
		return stats{}, err
	}
	return b.read(f)
}

func (b *board) measureAfter(before, ch, n int) (stats, error) {
	f, err := b.cmd(fmt.Sprintf("X %d %d %d", before, ch, n))
	if err != nil {
		return stats{}, err
	}
	return b.read(f)
}

func (b *board) ok(line string) error {
	f, err := b.cmd(line)
	if err != nil {
		return err
	}
	if f[0] != "OK" {
		return fmt.Errorf("%s: %s: got %q", b.name, line, strings.Join(f, " "))
	}
	return nil
}

type peerInfo struct {
	kind     string
	max      int
	supplyMV int
}

type check struct {
	dut, peer *board
	info      peerInfo
	hiz       bool
	settle    time.Duration
	fails     int
}

func (c *check) result(pass bool, name, format string, args ...any) {
	word := "PASS"
	if !pass {
		word = "FAIL"
		c.fails++
	}
	fmt.Printf("%s %s %s\n", word, name, fmt.Sprintf(format, args...))
}

func (c *check) skip(name, why string) {
	fmt.Printf("SKIP %s %s\n", name, why)
}

func (c *check) set(level int) error {
	if err := c.peer.ok(fmt.Sprintf("S %d", level)); err != nil {
		return err
	}
	time.Sleep(c.settle)
	return nil
}

func (c *check) ref(high bool) error {
	v := 0
	if high {
		v = 1
	}
	if err := c.peer.ok(fmt.Sprintf("R %d", v)); err != nil {
		return err
	}
	time.Sleep(c.settle)
	return nil
}

func pct(v float64) float64 { return v * 100 / fullScale }

func (c *check) levels() error {
	if err := c.set(0); err != nil {
		return err
	}
	if err := c.ref(false); err != nil {
		return err
	}
	sig, err := c.dut.measure(chSig, 64)
	if err != nil {
		return err
	}
	c.result(sig.mean <= 0.005*fullScale, "level-sig-low", "mean=%.0f (%.2f%%)", sig.mean, pct(sig.mean))
	ref, err := c.dut.measure(chRef, 64)
	if err != nil {
		return err
	}
	c.result(ref.mean <= 0.005*fullScale, "level-ref-low", "mean=%.0f (%.2f%%)", ref.mean, pct(ref.mean))

	if err := c.ref(true); err != nil {
		return err
	}
	ref, err = c.dut.measure(chRef, 64)
	if err != nil {
		return err
	}
	minRef := 0.9
	if c.info.kind == "dac" {
		minRef = 0.5
	}
	c.result(ref.mean >= minRef*fullScale, "level-ref-high", "mean=%.0f (%.2f%%)", ref.mean, pct(ref.mean))

	if err := c.set(c.info.max); err != nil {
		return err
	}
	sig, err = c.dut.measure(chSig, 64)
	if err != nil {
		return err
	}
	if c.info.kind == "dac" {
		// The DAC full scale is one LSB below its supply.
		want := ref.mean * float64(c.info.max) / float64(c.info.max+1)
		c.result(math.Abs(sig.mean-want) <= 0.01*fullScale, "level-sig-high", "mean=%.0f ref=%.0f", sig.mean, ref.mean)
	} else {
		c.result(sig.mean >= 0.9*fullScale, "level-sig-high", "mean=%.0f (%.2f%%)", sig.mean, pct(sig.mean))
	}
	return nil
}

func (c *check) ramp() error {
	if err := c.ref(true); err != nil {
		return err
	}
	ref, err := c.dut.measure(chRef, 64)
	if err != nil {
		return err
	}
	const steps = 10
	codes := make([]int, steps+1)
	vals := make([]float64, steps+1)
	for i := range codes {
		codes[i] = (i*c.info.max + steps/2) / steps
		if err := c.set(codes[i]); err != nil {
			return err
		}
		s, err := c.dut.measure(chSig, 64)
		if err != nil {
			return err
		}
		vals[i] = s.mean
		fmt.Printf("# ramp code=%d mean=%.0f sd=%.1f\n", codes[i], s.mean, s.sd)
	}

	mono := true
	for i := 1; i < len(vals); i++ {
		if vals[i] < vals[i-1]-0.002*fullScale {
			mono = false
		}
	}
	c.result(mono, "ramp-monotonic", "%d steps", steps)

	worst, worstCode := 0.0, 0
	if c.info.kind == "dac" {
		for i, code := range codes {
			want := ref.mean * float64(code) / float64(c.info.max+1)
			if e := math.Abs(vals[i] - want); e > worst {
				worst, worstCode = e, code
			}
		}
		c.result(worst <= 0.01*fullScale, "ramp-ratio", "worst=%.0f (%.2f%%) at code %d", worst, pct(worst), worstCode)
		return nil
	}

	// The PWM supply is not known, so fit a line through 20% and 70% duty.
	lo, hi := 2, 7
	slope := (vals[hi] - vals[lo]) / float64(codes[hi]-codes[lo])
	gain := slope * float64(c.info.max+1) / fullScale
	checked := 0
	for i, code := range codes {
		if code == 0 || vals[i] >= 0.98*fullScale {
			continue
		}
		want := vals[lo] + slope*float64(code-codes[lo])
		if e := math.Abs(vals[i] - want); e > worst {
			worst, worstCode = e, code
		}
		checked++
	}
	c.result(worst <= 0.01*fullScale, "ramp-linear", "worst=%.0f (%.2f%%) at code %d, %d points", worst, pct(worst), worstCode, checked)
	c.result(gain >= 0.8 && gain <= 1.25, "ramp-gain", "peer supply / AVCC = %.3f", gain)
	return nil
}

func (c *check) configs() error {
	if err := c.set(c.info.max / 2); err != nil {
		return err
	}
	cfgs := []struct {
		name                string
		res, samples, smpUs int
	}{
		{"default", 0, 0, 0},
		{"12bit", 12, 0, 0},
		{"12bit-add16", 12, 16, 0},
		{"avg2", 0, 2, 0},
		{"avg4", 0, 4, 0},
		{"sample1us", 0, 0, 1},
		{"sample5us", 0, 0, 5},
	}
	var base float64
	for i, cf := range cfgs {
		if err := c.dut.ok(fmt.Sprintf("C %d %d %d", cf.res, cf.samples, cf.smpUs)); err != nil {
			return err
		}
		s, err := c.dut.measure(chSig, 64)
		if err != nil {
			return err
		}
		if i == 0 {
			base = s.mean
			fmt.Printf("# config default mean=%.0f\n", base)
			continue
		}
		d := s.mean - base
		c.result(math.Abs(d) <= 0.003*fullScale, "config-"+cf.name, "mean=%.0f diff=%+.0f", s.mean, d)
	}
	return c.dut.ok("C 0 0 0")
}

// noise grades the DUT's own input. Peer inputs also carry the peer supply noise.
func (c *check) noise() error {
	if err := c.set(c.info.max / 2); err != nil {
		return err
	}
	if err := c.ref(true); err != nil {
		return err
	}
	for _, ch := range []struct {
		name string
		ch   int
	}{{"sig", chSig}, {"ref", chRef}} {
		r, err := c.dut.measure(ch.ch, 256)
		if err != nil {
			return err
		}
		fmt.Printf("# noise %s sd=%.1f p-p=%d\n", ch.name, r.sd, r.maxV-r.minV)
	}
	if !c.hiz {
		c.skip("noise", "no input on the DUT itself")
		return nil
	}
	s, err := c.dut.measure(chHiZ, 256)
	if err != nil {
		return err
	}
	limit := 0.0005 * fullScale
	c.result(s.sd <= limit, "noise", "sd=%.1f p-p=%d limit=%.0f", s.sd, s.maxV-s.minV, limit)
	return nil
}

// settle reads the high impedance input right after inputs at both rails.
func (c *check) settleCheck() error {
	if !c.hiz {
		c.skip("settle", "no high impedance input on this DUT")
		return nil
	}
	if err := c.ref(true); err != nil {
		return err
	}
	if err := c.set(0); err != nil {
		return err
	}
	base, err := c.dut.measure(chHiZ, 64)
	if err != nil {
		return err
	}
	for _, tc := range []struct {
		name string
		ch   int
	}{{"settle-after-high", chRef}, {"settle-after-low", chSig}} {
		s, err := c.dut.measureAfter(tc.ch, chHiZ, 64)
		if err != nil {
			return err
		}
		d := s.mean - base.mean
		c.result(math.Abs(d) <= 0.003*fullScale, tc.name, "mean=%.0f base=%.0f diff=%+.0f", s.mean, base.mean, d)
	}
	return nil
}

func (c *check) temperature() error {
	var temps []float64
	for i := 0; i < 5; i++ {
		f, err := c.dut.cmd("T")
		if err != nil {
			return err
		}
		if len(f) != 2 || f[0] != "T" {
			return fmt.Errorf("bad temperature reply %q", strings.Join(f, " "))
		}
		v, err := strconv.ParseInt(f[1], 10, 32)
		if err != nil {
			return err
		}
		temps = append(temps, float64(v)/1000)
		time.Sleep(200 * time.Millisecond)
	}
	lo, hi := temps[0], temps[0]
	for _, t := range temps {
		lo, hi = math.Min(lo, t), math.Max(hi, t)
	}
	c.result(lo >= 0 && hi <= 70, "temp-range", "%.1f to %.1f C", lo, hi)
	c.result(hi-lo <= 3, "temp-steady", "spread %.1f C", hi-lo)
	return nil
}

func main() {
	dutPort := flag.String("port", "", "USB serial port of the device under test")
	peerPort := flag.String("peer-port", "", "USB serial port of the peer")
	tau := flag.Duration("rc-tau", 10*time.Millisecond, "RC filter time constant of a PWM peer")
	flag.Parse()
	if *dutPort == "" || *peerPort == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*dutPort, *peerPort, *tau); err != nil {
		fmt.Println("ERROR", err)
		os.Exit(2)
	}
}

func run(dutPort, peerPort string, tau time.Duration) error {
	dut, err := open("dut", dutPort)
	if err != nil {
		return err
	}
	defer dut.port.Close()
	peer, err := open("peer", peerPort)
	if err != nil {
		return err
	}
	defer peer.port.Close()

	if err := dut.ping(10 * time.Second); err != nil {
		return err
	}
	if err := peer.ping(10 * time.Second); err != nil {
		return err
	}
	f, err := peer.cmd("I")
	if err != nil {
		return err
	}
	if len(f) != 4 || f[0] != "PEER" {
		return fmt.Errorf("bad peer info %q", strings.Join(f, " "))
	}
	c := &check{dut: dut, peer: peer}
	c.info.kind = f[1]
	c.info.max, _ = strconv.Atoi(f[2])
	c.info.supplyMV, _ = strconv.Atoi(f[3])
	switch c.info.kind {
	case "dac":
		c.settle = 5 * time.Millisecond
	case "pwm":
		// 14-bit settling needs about 10 time constants.
		c.settle = 12 * tau
	default:
		return fmt.Errorf("unknown peer kind %q", c.info.kind)
	}
	f, err = dut.cmd("I")
	if err != nil {
		return err
	}
	c.hiz = len(f) == 2 && f[1] == "1"
	fmt.Printf("# peer %s max=%d supply=%dmV, settle %v\n", c.info.kind, c.info.max, c.info.supplyMV, c.settle)

	groups := []struct {
		name string
		fn   func() error
	}{
		{"levels", c.levels},
		{"ramp", c.ramp},
		{"configs", c.configs},
		{"noise", c.noise},
		{"settle", c.settleCheck},
		{"temperature", c.temperature},
	}
	for _, g := range groups {
		fmt.Println("RUN", g.name)
		start := time.Now()
		if err := g.fn(); err != nil {
			return errors.Join(fmt.Errorf("group %s", g.name), err)
		}
		fmt.Printf("END %s %dms\n", g.name, time.Since(start).Milliseconds())
	}
	peer.ok("S 0")
	peer.ok("R 0")
	fmt.Println("DONE")
	if c.fails > 0 {
		os.Exit(1)
	}
	return nil
}
