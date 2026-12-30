//go:build tinygo

package main

import (
	"strconv"

	"github.com/tinygo-org/tinypass/qbs/dev"
)

type baudSetter interface {
	SetBaudRate(uint32) error
	GetBaudRate() uint32
}

func main() {
	dev.Main("spi", []dev.Test{
		{Name: "baud-sweep", Run: baudSweep},
	})
}

// baudSweep checks that SetBaudRate never picks a rate above the request and
// only fails at the ends of the range.
func baudSweep(t *dev.T) {
	bus, ok := spiBus()
	if !ok {
		t.Skip("no SPI bus with SetBaudRate and GetBaudRate")
		return
	}
	if err := configureSPI(); err != nil {
		t.Fail("configure: " + err.Error())
		return
	}
	var n, errs int
	var firstOK, lastOK, firstErrAfterOK uint32
	for r := uint32(1); r <= 100_000_000; r = nextRate(r) {
		n++
		if err := bus.SetBaudRate(r); err != nil {
			errs++
			if firstOK != 0 && firstErrAfterOK == 0 {
				firstErrAfterOK = r
			}
			continue
		}
		if firstErrAfterOK != 0 {
			t.Fail("rate " + utoa(firstErrAfterOK) + " fails but " + utoa(r) + " works")
		}
		if firstOK == 0 {
			firstOK = r
		}
		lastOK = r
		if got := bus.GetBaudRate(); got > r || got == 0 {
			t.Fail("asked for " + utoa(r) + " Hz, got " + utoa(got) + " Hz")
		}
	}
	t.Val("rates", strconv.Itoa(n))
	t.Val("errors", strconv.Itoa(errs))
	t.Val("lowest_ok", utoa(firstOK))
	t.Val("highest_ok", utoa(lastOK))
	if firstOK == 0 {
		t.Fail("SetBaudRate failed for every rate")
	}
}

// nextRate steps by about 0.05%, every rate up to 2 kHz, about 25000 rates.
func nextRate(r uint32) uint32 {
	return r + r/2000 + 1
}

func utoa(v uint32) string { return strconv.FormatUint(uint64(v), 10) }
