package frame

import (
	"bytes"
	"testing"
)

// romLog is the boot output of a XIAO ESP32-C3 on UART0.
const romLog = "ESP-ROM:esp32c3-api1-20210207\r\n" +
	"Build:Feb  7 2021\r\n" +
	"rst:0x15 (USB_UART_CHIP_RESET),boot:0xd (SPI_FAST_FLASH_BOOT)\r\n" +
	"Saved PC:0x40380b8a\r\n" +
	"SPIWP:0xee\r\n" +
	"mode:DIO, clock div:1\r\n" +
	"load:0x3fcd5820,len:0x1\r\n"

func encode(cmd byte, args ...byte) []byte {
	var b Builder
	b.Reset(cmd)
	for _, a := range args {
		b.Byte(a)
	}
	buf := make([]byte, MaxLen)
	return buf[:b.Encode(buf)]
}

// parse feeds in and returns the commands and arguments of the frames found.
func parse(in []byte) [][]byte {
	var p Parser
	var got [][]byte
	for _, c := range in {
		if f, ok := p.Feed(c); ok {
			g := []byte{f.Cmd}
			for {
				v, ok := f.Byte()
				if !ok {
					break
				}
				g = append(g, v)
			}
			got = append(got, g)
		}
	}
	return got
}

func TestCRC8(t *testing.T) {
	var crc byte
	for _, c := range []byte("123456789") {
		crc = crc8(crc, c)
	}
	if crc != 0xF4 {
		t.Errorf("crc8 check value = %#x, want 0xf4", crc)
	}
}

func TestRoundTrip(t *testing.T) {
	var b Builder
	b.Reset('G').Byte(0x03).U16(1000).U16(0xA5A5).U32(0x01020304)
	buf := make([]byte, MaxLen)
	n := b.Encode(buf)

	var p Parser
	var f *Frame
	for i, c := range buf[:n] {
		var ok bool
		f, ok = p.Feed(c)
		if ok != (i == n-1) {
			t.Fatalf("byte %d: frame done = %v", i, ok)
		}
	}
	if f.Cmd != 'G' || f.Len() != 9 {
		t.Fatalf("cmd %q len %d", f.Cmd, f.Len())
	}
	if v, _ := f.Byte(); v != 3 {
		t.Errorf("byte = %d", v)
	}
	if v, _ := f.U16(); v != 1000 {
		t.Errorf("u16 = %d", v)
	}
	if v, _ := f.U16(); v != 0xA5A5 {
		t.Errorf("u16 = %#x", v)
	}
	if v, ok := f.U32(); v != 0x01020304 || !ok {
		t.Errorf("u32 = %#x %v", v, ok)
	}
	if _, ok := f.Byte(); ok {
		t.Error("read past the arguments")
	}
}

func TestNoise(t *testing.T) {
	want := [][]byte{{'L', 1}, {'P'}}
	cases := map[string][]byte{
		"rom log":         []byte(romLog),
		"stray sync":      {Sync},
		"two stray syncs": {Sync, Sync},
		"sync then text":  append([]byte{Sync}, "LA"...),
		"zero bytes":      {0, 0, 0xff, 0xf8},
	}
	for name, noise := range cases {
		in := append([]byte{}, noise...)
		in = append(in, encode('L', 1)...)
		in = append(in, encode('P')...)
		if got := parse(in); !equal(got, want) {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	if got := parse([]byte(romLog)); len(got) != 0 {
		t.Errorf("rom log alone gave frames %q", got)
	}
}

// A stray Sync and a small byte look like a frame start. Reset after the link
// goes idle drops it before the next frame arrives.
func TestResetAfterGap(t *testing.T) {
	var p Parser
	for _, c := range []byte{Sync, '\n'} {
		p.Feed(c)
	}
	if !p.Busy() {
		t.Fatal("parser not inside a frame")
	}
	p.Reset()
	var got int
	for _, c := range encode('P') {
		if _, ok := p.Feed(c); ok {
			got++
		}
	}
	if got != 1 {
		t.Errorf("got %d frames after Reset, want 1", got)
	}
}

func TestBadCRC(t *testing.T) {
	bad := encode('L', 1)
	bad[len(bad)-1] ^= 1
	in := append(bad, encode('P')...)
	if got := parse(in); !equal(got, [][]byte{{'P'}}) {
		t.Errorf("got %q", got)
	}
}

func TestCorruptByte(t *testing.T) {
	for i := 1; i < 5; i++ {
		f := encode('D', 7, 9)
		f[i] ^= 0x10
		in := append(f, encode('P')...)
		got := parse(in)
		if len(got) == 0 || !bytes.Equal(got[len(got)-1], []byte{'P'}) {
			t.Errorf("corrupt byte %d: got %q", i, got)
		}
		for _, g := range got {
			if g[0] == 'D' {
				t.Errorf("corrupt byte %d: accepted %q", i, g)
			}
		}
	}
}

func TestTooManyArgs(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("no panic")
		}
	}()
	var b Builder
	b.Reset('X')
	for i := 0; i <= MaxArgs; i++ {
		b.Byte(0)
	}
}

func equal(a, b [][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !bytes.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}
