//go:build tinygo

// DUT firmware for adccheck. The protocol is in ../README.md.
package main

import (
	"machine"
	"strconv"
	"strings"
)

var chans [3]machine.ADC

func main() {
	machine.InitADC()
	chans = [3]machine.ADC{{Pin: refPin}, {Pin: sigPin}, {Pin: hizPin}}
	configure(machine.ADCConfig{})

	var line []byte
	for {
		b, err := machine.Serial.ReadByte()
		if err != nil {
			continue
		}
		if b == '\r' {
			continue
		}
		if b != '\n' {
			if len(line) < 64 {
				line = append(line, b)
			}
			continue
		}
		run(strings.Fields(string(line)))
		line = line[:0]
	}
}

func configure(c machine.ADCConfig) bool {
	ok := true
	for i := range chans {
		if chans[i].Pin == machine.NoPin {
			continue
		}
		if err := chans[i].Configure(c); err != nil {
			ok = false
		}
	}
	return ok
}

func run(f []string) {
	if len(f) == 0 {
		return
	}
	args := make([]uint32, len(f)-1)
	for i, s := range f[1:] {
		v, err := strconv.ParseUint(s, 10, 32)
		if err != nil {
			println("ERR bad number", s)
			return
		}
		args[i] = uint32(v)
	}
	switch {
	case f[0] == "P":
		println("PONG")
	case f[0] == "I":
		hiz := 0
		if hizPin != machine.NoPin {
			hiz = 1
		}
		println("DUT", hiz)
	case f[0] == "C" && len(args) == 3:
		if configure(machine.ADCConfig{Resolution: args[0], Samples: args[1], SampleTime: args[2]}) {
			println("OK")
		} else {
			println("ERR configure")
		}
	case f[0] == "M" && len(args) == 2 && validChan(args[0]):
		measure(machine.NoPin, args[0], args[1])
	case f[0] == "X" && len(args) == 3 && validChan(args[0]) && validChan(args[1]):
		measure(chans[args[0]].Pin, args[1], args[2])
	case f[0] == "T":
		println("T", machine.ReadTemperature())
	default:
		println("ERR unknown command", f[0])
	}
}

func validChan(ch uint32) bool {
	return ch < uint32(len(chans)) && chans[ch].Pin != machine.NoPin
}

// measure reads channel ch n times. If before is set, it reads before first each time.
func measure(before machine.Pin, ch, n uint32) {
	var sum, sumsq uint64
	minV, maxV := uint16(0xffff), uint16(0)
	for i := uint32(0); i < n; i++ {
		if before != machine.NoPin {
			machine.ADC{Pin: before}.Get()
		}
		v := chans[ch].Get()
		sum += uint64(v)
		sumsq += uint64(v) * uint64(v)
		minV = min(minV, v)
		maxV = max(maxV, v)
	}
	println("V", n, sum, minV, maxV, sumsq)
}
