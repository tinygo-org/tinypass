//go:build tinygo && !rp2040 && !rp2350 && !ra4m1 && !esp32 && !(avr && (atmega || atmega32u4)) && !esp32c3 && !esp32c5 && !esp32c6 && !esp32p4 && !(sam && atsamd21)

package main

func spiBus() (baudSetter, bool) { return nil, false }

func configureSPI() error { return nil }
