// Package frame encodes and decodes the commands a DUT sends to its peer.
//
// A frame is Sync, the argument count, the command byte, the arguments and a
// CRC-8 of the count, command and arguments. Sync is not 7-bit ASCII, so boot
// text such as the ESP32 ROM log on the link cannot start a frame.
package frame

const (
	Sync    = 0xA5
	MaxArgs = 16

	// MaxLen is the size of an encoded frame with MaxArgs arguments.
	MaxLen = MaxArgs + 4
)

// crc8 is CRC-8/SMBUS, polynomial 0x07 and initial value 0.
func crc8(crc, b byte) byte {
	crc ^= b
	for i := 0; i < 8; i++ {
		if crc&0x80 != 0 {
			crc = crc<<1 ^ 0x07
		} else {
			crc <<= 1
		}
	}
	return crc
}

// Builder collects the arguments of one command.
type Builder struct {
	cmd  byte
	n    int
	args [MaxArgs]byte
}

// Reset starts a new command.
func (b *Builder) Reset(cmd byte) *Builder {
	b.cmd = cmd
	b.n = 0
	return b
}

func (b *Builder) Byte(v byte) *Builder {
	if b.n == MaxArgs {
		panic("frame: too many arguments")
	}
	b.args[b.n] = v
	b.n++
	return b
}

func (b *Builder) U16(v uint16) *Builder {
	return b.Byte(byte(v)).Byte(byte(v >> 8))
}

func (b *Builder) U32(v uint32) *Builder {
	return b.U16(uint16(v)).U16(uint16(v >> 16))
}

// Encode writes the frame to buf, which must hold MaxLen bytes, and returns its length.
func (b *Builder) Encode(buf []byte) int {
	buf[0] = Sync
	buf[1] = byte(b.n)
	buf[2] = b.cmd
	crc := crc8(crc8(0, buf[1]), b.cmd)
	for i := 0; i < b.n; i++ {
		buf[3+i] = b.args[i]
		crc = crc8(crc, b.args[i])
	}
	buf[3+b.n] = crc
	return b.n + 4
}

// Frame is a received command. The getters read the arguments in order and
// return false when the frame has no more.
type Frame struct {
	Cmd  byte
	n    int
	pos  int
	args [MaxArgs]byte
}

// Len returns the number of arguments.
func (f *Frame) Len() int { return f.n }

func (f *Frame) Byte() (byte, bool) {
	if f.pos >= f.n {
		return 0, false
	}
	v := f.args[f.pos]
	f.pos++
	return v, true
}

func (f *Frame) U16() (uint16, bool) {
	lo, ok1 := f.Byte()
	hi, ok2 := f.Byte()
	return uint16(lo) | uint16(hi)<<8, ok1 && ok2
}

func (f *Frame) U32() (uint32, bool) {
	lo, ok1 := f.U16()
	hi, ok2 := f.U16()
	return uint32(lo) | uint32(hi)<<16, ok1 && ok2
}

const (
	stSync = iota
	stLen
	stCmd
	stArgs
	stCRC
)

// Parser finds frames in a byte stream and drops everything else.
type Parser struct {
	state int
	crc   byte
	f     Frame
}

// Busy reports whether the parser is inside a frame.
func (p *Parser) Busy() bool { return p.state != stSync }

// Reset drops a partial frame. Call it when the link has been idle in the middle of a frame.
func (p *Parser) Reset() { p.state = stSync }

// Feed adds one byte and returns the frame when b completes a valid one.
// The frame stays valid until the next call to Feed.
func (p *Parser) Feed(b byte) (*Frame, bool) {
	switch p.state {
	case stSync:
		if b == Sync {
			p.state = stLen
		}
	case stLen:
		// A count above MaxArgs is not a frame. Sync there starts a new one.
		if int(b) > MaxArgs {
			if b != Sync {
				p.state = stSync
			}
			break
		}
		p.f.n = int(b)
		p.f.pos = 0
		p.crc = crc8(0, b)
		p.state = stCmd
	case stCmd:
		p.f.Cmd = b
		p.crc = crc8(p.crc, b)
		p.state = stArgs
		if p.f.n == 0 {
			p.state = stCRC
		}
	case stArgs:
		p.f.args[p.f.pos] = b
		p.crc = crc8(p.crc, b)
		p.f.pos++
		if p.f.pos == p.f.n {
			p.state = stCRC
		}
	case stCRC:
		p.state = stSync
		if b == p.crc {
			p.f.pos = 0
			return &p.f, true
		}
	}
	return nil, false
}
