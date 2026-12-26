//go:build tinygo && avr

package peer

import "device/avr"

// ReadICR1 reads the 16-bit capture register, low byte first (ATmega328P section 16.3).
func ReadICR1() uint16 {
	lo := avr.ICR1L.Get()
	hi := avr.ICR1H.Get()
	return uint16(lo) | uint16(hi)<<8
}

func ReadTCNT1() uint16 {
	lo := avr.TCNT1L.Get()
	hi := avr.TCNT1H.Get()
	return uint16(lo) | uint16(hi)<<8
}

func StopTimer1() {
	avr.TCCR1B.Set(0)
}
