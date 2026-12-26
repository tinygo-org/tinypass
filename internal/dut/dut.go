//go:build tinygo

// Package dut provides common helpers for tinypass DUT firmwares.
package dut

import (
	"machine"
	"time"

	"github.com/tinygo-org/tinypass/internal/frame"
)

const (
	CtrlBaud  = 115200
	hexDigits = "0123456789abcdef"
)

func Utoa(v uint32) string {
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

func Itoa64(v int64) string {
	if v < 0 {
		return "-" + Utoa(uint32(-v))
	}
	return Utoa(uint32(v))
}

func Btoa(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func HexByte(b byte) string {
	return string([]byte{hexDigits[b>>4], hexDigits[b&0x0F]})
}

func Hex32(v uint32) string {
	var buf [8]byte
	for i := 7; i >= 0; i-- {
		buf[i] = hexDigits[v&0xF]
		v >>= 4
	}
	return "0x" + string(buf[:])
}

func ErrText(err error) string {
	if err == nil {
		return "nil"
	}
	return err.Error()
}

func GetU16(b []byte) uint16 {
	return uint16(b[0]) | uint16(b[1])<<8
}

func GetU32(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

func ConfigureLink(baud uint32) {
	Link.Configure(LinkPins(machine.UARTConfig{BaudRate: baud}))
}

func DrainLink() {
	for Link.Buffered() > 0 {
		Link.ReadByte()
	}
}

func ReadLinkByte(timeout time.Duration) (byte, bool) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if b, err := Link.ReadByte(); err == nil {
			return b, true
		}
	}
	return 0, false
}

func ReadLinkBytes(buf []byte, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for i := range buf {
		for {
			if b, err := Link.ReadByte(); err == nil {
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

var (
	cmd    frame.Builder
	cmdBuf [frame.MaxLen]byte
)

// Cmd starts a command for the peer. Add its arguments, then call Send.
func Cmd(c byte) *frame.Builder {
	return cmd.Reset(c)
}

// Send writes the command started by Cmd to the link as one frame.
func Send() {
	n := cmd.Encode(cmdBuf[:])
	for _, b := range cmdBuf[:n] {
		Link.WriteByte(b)
	}
}

// PingPeer checks that the peer answers. A peer built before command frames
// does not answer, so reflash it when this fails.
func PingPeer() bool {
	for attempt := 0; attempt < 5; attempt++ {
		DrainLink()
		Cmd('P')
		Send()
		if b, ok := ReadLinkByte(200 * time.Millisecond); ok && b == 'K' {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// WaitStart prints READY every second until one of cmds arrives on machine.Serial.
func WaitStart(cmds ...byte) byte {
	next := time.Now()
	for {
		if b, err := machine.Serial.ReadByte(); err == nil {
			for _, c := range cmds {
				if b == c {
					return b
				}
			}
		}
		if !time.Now().Before(next) {
			println("READY")
			next = time.Now().Add(time.Second)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// DrainSerial discards any pending bytes from machine.Serial.
func DrainSerial() {
	for {
		if _, err := machine.Serial.ReadByte(); err != nil {
			return
		}
	}
}

func RunGroup(name string, fn func()) {
	println("RUN " + name)
	start := time.Now()
	fn()
	println("END " + name + " " + Itoa64(time.Since(start).Milliseconds()) + "ms")
}

func Pass(name, detail string) {
	println("PASS " + name + " " + detail)
}

func Fail(name, detail string) {
	println("FAIL " + name + " " + detail)
}

func Skip(name, detail string) {
	println("SKIP " + name + " " + detail)
}
