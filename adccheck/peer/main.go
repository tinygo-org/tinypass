//go:build tinygo

// Peer firmware for adccheck. The protocol is in ../README.md.
package main

import "machine"

func main() {
	initOutput()
	refPin.Configure(machine.PinConfig{Mode: machine.PinOutput})
	refPin.Low()

	var line [16]byte
	n := 0
	for {
		b, err := machine.Serial.ReadByte()
		if err != nil {
			continue
		}
		if b == '\r' {
			continue
		}
		if b != '\n' {
			if n < len(line) {
				line[n] = b
				n++
			}
			continue
		}
		run(line[:n])
		n = 0
	}
}

func run(l []byte) {
	if len(l) == 0 {
		return
	}
	v, ok := parseArg(l[1:])
	switch l[0] {
	case 'P':
		println("PONG")
	case 'I':
		println("PEER", outputKind, outputMax, supplyMV)
	case 'S':
		if !ok || v > outputMax {
			println("ERR level")
			return
		}
		setOutput(v)
		println("OK")
	case 'R':
		if !ok || v > 1 {
			println("ERR ref")
			return
		}
		refPin.Set(v == 1)
		println("OK")
	default:
		println("ERR unknown command")
	}
}

func parseArg(b []byte) (uint32, bool) {
	for len(b) > 0 && b[0] == ' ' {
		b = b[1:]
	}
	if len(b) == 0 {
		return 0, false
	}
	var v uint32
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + uint32(c-'0')
	}
	return v, true
}
