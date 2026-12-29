package checks

import (
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"
	"unsafe"
)

var errSim = errors.New("simulated error")

// simFlash is a NOR flash. Writing only clears bits. The program lies in front
// of the range that the cases may use. The bugs copy the behavior of drivers.
type simFlash struct {
	mem   []byte
	write func(s *simFlash, p []byte, off int64) (int, error)
	erase func(s *simFlash, start, length int64) error
	read  func(s *simFlash, p []byte, off int64) (int, error)

	writeBlock, eraseBlock int64
	resize                 int64
	// empty is set for a new chip, which holds only 0xff.
	empty bool
}

const (
	simProgram = 64 << 10
	smallSim   = 256 << 10
	largeSim   = 4 << 20
	mega       = 1 << 20
)

func newSim(size, writeBlock, eraseBlock int64) *simFlash {
	return &simFlash{
		mem:        make([]byte, simProgram+size),
		write:      goodWrite,
		erase:      goodErase,
		read:       goodRead,
		writeBlock: writeBlock,
		eraseBlock: eraseBlock,
	}
}

func (s *simFlash) Size() int64           { return int64(len(s.mem)) - simProgram + s.resize }
func (s *simFlash) WriteBlockSize() int64 { return s.writeBlock }
func (s *simFlash) EraseBlockSize() int64 { return s.eraseBlock }

func (s *simFlash) ReadAt(p []byte, off int64) (int, error)  { return s.read(s, p, off) }
func (s *simFlash) WriteAt(p []byte, off int64) (int, error) { return s.write(s, p, off) }
func (s *simFlash) EraseBlocks(start, length int64) error    { return s.erase(s, start, length) }

func (s *simFlash) outside(off, n int64) bool {
	return off < 0 || n < 0 || off > s.Size() || n > s.Size()-off
}

// program clears bits. Addresses wrap around at the end of the chip.
func (s *simFlash) program(off int64, p []byte) {
	for i, b := range p {
		s.mem[s.wrap(off+int64(i))] &= b
	}
}

func (s *simFlash) wrap(off int64) int64 {
	n := int64(len(s.mem))
	return ((off+simProgram)%n + n) % n
}

func (s *simFlash) blank(start, length int64) {
	for i := start * s.eraseBlock; i < (start+length)*s.eraseBlock; i++ {
		s.mem[s.wrap(i)] = erased
	}
}

func goodRead(s *simFlash, p []byte, off int64) (int, error) {
	if s.outside(off, int64(len(p))) {
		return 0, errSim
	}
	return copy(p, s.mem[simProgram+off:]), nil
}

func goodWrite(s *simFlash, p []byte, off int64) (int, error) {
	if s.outside(off, int64(len(p))) {
		return 0, errSim
	}
	s.program(off, p)
	return len(p), nil
}

func goodErase(s *simFlash, start, length int64) error {
	if s.outside(start*s.eraseBlock, length*s.eraseBlock) {
		return errSim
	}
	s.blank(start, length)
	return nil
}

// checked runs a driver function after the range check that all of them do.
func checked(f func(s *simFlash, p []byte, off int64) (int, error)) func(*simFlash, []byte, int64) (int, error) {
	return func(s *simFlash, p []byte, off int64) (int, error) {
		if s.outside(off, int64(len(p))) {
			return 0, errSim
		}
		if len(p) == 0 {
			return 0, nil
		}
		return f(s, p, off)
	}
}

// appendPad pads p in place if it has room.
func appendPad(p []byte, block int64) []byte {
	for int64(len(p))%block != 0 {
		p = append(p, 0xff)
	}
	return p
}

// wordsOnly writes page by page and refuses parts that are not whole words.
func wordsOnly(s *simFlash, off int64, p []byte) bool {
	for len(p) > 0 {
		n := min(int64(len(p)), pageSize-(simProgram+off)%pageSize)
		if n%4 != 0 {
			return false
		}
		s.program(off, p[:n])
		off += n
		p = p[n:]
	}
	return true
}

// wordWrite pads the length to whole words, but not the start.
var wordWrite = checked(func(s *simFlash, p []byte, off int64) (int, error) {
	padded := appendPad(p, 4)
	if !wordsOnly(s, off, padded) {
		return 0, errSim
	}
	return len(padded), nil
})

// rp2040Write is writeAt of the RP2040 before tinygo-org/tinygo#7444. The chip
// wraps around inside a page.
var rp2040Write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
	padded := appendPad(p, 256)
	for i, b := range padded {
		at := off + int64(i)
		page := (off + int64(i)&^255) &^ 255
		s.program(page+at&255, []byte{b})
	}
	return len(padded), nil
})

// runCase returns the number of failures of each kind.
func runCase(t *testing.T, s *simFlash, name string, wrong bool) map[string]int {
	t.Helper()
	for i := range s.mem {
		s.mem[i] = byte(i * 7)
		if s.empty && i >= simProgram {
			s.mem[i] = erased
		}
	}
	for _, c := range Cases {
		if c.Name != name {
			continue
		}
		kinds := map[string]int{}
		var lines []string
		n := Run(c, s, func(l string) { lines = append(lines, l) }, wrong)
		for _, l := range lines {
			if rest, ok := strings.CutPrefix(l, "# "+name+" failures:"); ok {
				rest, _, _ = strings.Cut(rest, ",")
				for _, f := range strings.Fields(rest) {
					kind, count, _ := strings.Cut(f, "=")
					kinds[kind], _ = strconv.Atoi(count)
				}
			}
			t.Log(l)
		}
		sum := 0
		for _, v := range kinds {
			sum += v
		}
		pass := strings.HasPrefix(lines[len(lines)-2], "PASS "+name+" ")
		if sum != n || pass != (n == 0) {
			t.Errorf("%s: %d failures, but kinds %v and pass %v", name, n, kinds, pass)
		}
		return kinds
	}
	t.Fatalf("no case %s", name)
	return nil
}

func TestGoodFlash(t *testing.T) {
	for _, g := range [][3]int64{
		{smallSim, 4, 4096}, {smallSim, 256, 4096}, {smallSim, 64, 256}, {smallSim, 1, 4096},
		{smallSim, 512, 8192}, {smallSim, 8, 2048}, {smallSim, 4, 32768}, {8192, 4, 2048}, {smallSim, 256, 256},
		{largeSim, 4, 4096}, {largeSim, 256, 4096}, {largeSim, 4, 128 << 10},
	} {
		for _, empty := range []bool{false, true} {
			for _, c := range Cases {
				s := newSim(g[0], g[1], g[2])
				s.empty = empty
				if kinds := runCase(t, s, c.Name, false); len(kinds) > 0 {
					t.Errorf("size %d, write block %d, erase block %d, empty %v, %s: %v", g[0], g[1], g[2], empty, c.Name, kinds)
				}
				for i := range simProgram {
					if s.mem[i] != byte(i*7) {
						t.Fatalf("%s changed the program at %d", c.Name, i)
					}
				}
			}
		}
	}
}

// TestEOF checks that a read up to the last byte may return io.EOF.
func TestEOF(t *testing.T) {
	for _, c := range Cases {
		s := newSim(smallSim, 4, 4096)
		s.read = func(s *simFlash, p []byte, off int64) (int, error) {
			n, err := goodRead(s, p, off)
			if err == nil && off+int64(n) == s.Size() {
				err = io.EOF
			}
			return n, err
		}
		if kinds := runCase(t, s, c.Name, false); len(kinds) > 0 {
			t.Errorf("%s: %v", c.Name, kinds)
		}
	}
}

// TestPartWrite checks that a write across the end may write the part inside the
// range before it returns an error, as io.WriterAt allows.
func TestPartWrite(t *testing.T) {
	for _, c := range Cases {
		s := newSim(smallSim, 4, 4096)
		s.write = func(s *simFlash, p []byte, off int64) (int, error) {
			if off >= 0 && off < s.Size() && off+int64(len(p)) > s.Size() {
				n, _ := goodWrite(s, p[:s.Size()-off], off)
				return n, errSim
			}
			return goodWrite(s, p, off)
		}
		if kinds := runCase(t, s, c.Name, false); len(kinds) > 0 {
			t.Errorf("%s: %v", c.Name, kinds)
		}
	}
}

func TestWrongExpectation(t *testing.T) {
	for _, c := range Cases {
		if kinds := runCase(t, newSim(smallSim, 4, 4096), c.Name, true); len(kinds) == 0 {
			t.Errorf("%s passed with a wrong expected value", c.Name)
		}
	}
}

// TestOutsideStops checks that outside erases no more after a refused erase
// changed data, or after one was not refused.
func TestOutsideStops(t *testing.T) {
	for _, refused := range []bool{true, false} {
		s := newSim(smallSim, 4, 4096)
		calls := 0
		s.erase = func(s *simFlash, start, length int64) error {
			if !s.outside(start*4096, length*4096) {
				return goodErase(s, start, length)
			}
			calls++
			if refused {
				s.blank(0, 1)
				return errSim
			}
			return nil
		}
		runCase(t, s, "outside", false)
		if calls != 1 {
			t.Errorf("refused=%v: %d erases outside the range", refused, calls)
		}
	}
}

// chunkedWrite writes only the first bytes of each call.
func chunkedWrite(limit int) func(*simFlash, []byte, int64) (int, error) {
	return checked(func(s *simFlash, p []byte, off int64) (int, error) {
		s.program(off, p[:min(limit, len(p))])
		return len(p), nil
	})
}

func eraseAtEnd(s *simFlash) {
	s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
		if off+int64(len(p)) == s.Size() {
			s.blank(s.Size()/s.eraseBlock-1, 1)
		}
		return goodWrite(s, p, off)
	})
}

type bug struct {
	name  string
	block int64
	bug   func(s *simFlash)
	// want lists case:kind pairs that must be there.
	want string
	// pass lists cases that must not fail.
	pass string
}

var bugs = []bug{
	{"size not a multiple", 4, func(s *simFlash) { s.resize = -100 }, "size:size", ""},
	{"erase block is not a power of two", 4, func(s *simFlash) { s.eraseBlock, s.resize = 6144, -4096 }, "size:size", ""},
	{"no flash", 4, func(s *simFlash) { s.resize = -(256 << 10) }, "size:size erase:setup unaligned:setup", ""},
	{"erase does nothing", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error { return nil }
	}, "erase:erase aligned:setup unaligned:setup buffer:setup pieces:setup end:setup bounds:setup", "size"},
	{"erase returns an error", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error { return errSim }
	}, "erase:erase aligned:setup unaligned:setup", "size"},
	{"erase does half a block", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error {
			for i := start * 4096; i < (start+length)*4096; i++ {
				if i%4096 < 2048 {
					s.mem[s.wrap(i)] = erased
				}
			}
			return nil
		}
	}, "erase:erase aligned:setup", "size"},
	{"erase does the next block too", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error {
			if err := goodErase(s, start, length); err != nil || length != 1 {
				return err
			}
			s.blank(start+1, 1)
			return nil
		}
	}, "erase:neighbour", "size aligned unaligned"},
	{"erase of no blocks erases one", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error { return goodErase(s, start, max(length, 1)) }
	}, "erase:neighbour", "size aligned unaligned"},
	{"write does nothing", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) { return len(p), nil })
	}, "erase:data address:data aligned:data unaligned:data buffer:data pieces:data end:data bounds:data", "size"},
	{"write stops after a page", 4, func(s *simFlash) {
		s.write = chunkedWrite(256)
	}, "aligned:data unaligned:data end:data", "size erase pieces bounds"},
	{"write stops after 1024 bytes", 4, func(s *simFlash) {
		s.write = chunkedWrite(1024)
	}, "aligned:data", "size erase address pieces"},
	{"write stops at an erase block", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			s.program(off, p[:min(int64(len(p)), 4096-off%4096)])
			return len(p), nil
		})
	}, "aligned:data unaligned:data", "size erase address pieces end"},
	{"erase of 2 blocks erases one", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error {
			if s.outside(start*4096, length*4096) {
				return errSim
			}
			if length == 2 {
				length = 1
			}
			return goodErase(s, start, length)
		}
	}, "erase:erase", "size address"},
	{"erase of 3 blocks erases two", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error {
			if s.outside(start*4096, length*4096) {
				return errSim
			}
			if length > 2 {
				length = 2
			}
			return goodErase(s, start, length)
		}
	}, "erase:erase", "size address"},
	{"erase of 64 KB does nothing", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error {
			if length >= 16 && !s.outside(start*4096, length*4096) {
				return nil
			}
			return goodErase(s, start, length)
		}
	}, "erase:erase", "size address aligned"},
	{"erase of 64 KB erases 32 KB", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error {
			if length >= 16 && !s.outside(start*4096, length*4096) {
				length -= 8
			}
			return goodErase(s, start, length)
		}
	}, "erase:erase", "size address aligned"},
	{"erase of more than 3 blocks erases 3", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error {
			if length > 3 && length < 16 && !s.outside(start*4096, length*4096) {
				length = 3
			}
			return goodErase(s, start, length)
		}
	}, "erase:erase", "size address aligned"},
	{"erase of 64 KB starts at a multiple of 64 KB", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error {
			if length >= 16 && !s.outside(start*4096, length*4096) {
				length += start % 16
				start -= start % 16
			}
			return goodErase(s, start, length)
		}
	}, "erase:neighbour", "size address aligned"},
	{"write stops at a multiple of 64 KB", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			s.program(off, p[:min(int64(len(p)), 64<<10-off%(64<<10))])
			return len(p), nil
		})
	}, "aligned:data unaligned:data", "size erase address read pieces end"},
	{"read stops at a multiple of 64 KB", 4, func(s *simFlash) {
		s.read = func(s *simFlash, p []byte, off int64) (int, error) {
			n, err := goodRead(s, p, off)
			if err == nil && off >= 0 {
				for i := 64<<10 - off%(64<<10); i < int64(n); i++ {
					p[i] = 0
				}
			}
			return n, err
		}
	}, "aligned:data", "size erase address read pieces end"},
	{"write from the flash", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			n := len(p)
			if unsafe.StringData(text) == &p[0] {
				p = make([]byte, n)
			}
			s.program(off, p)
			return n, nil
		})
	}, "constant:data", "size erase address aligned read unaligned buffer pieces end bounds outside"},
	{"second read of constant returns nothing", 4, func(s *simFlash) {
		s.read = func(s *simFlash, p []byte, off int64) (int, error) {
			if len(p) == len(text) && off%4096 == int64(len(text)) {
				return 0, nil
			}
			return goodRead(s, p, off)
		}
	}, "constant:read", ""},
	{"old cache for the second erased block", 4, func(s *simFlash) {
		var block int64 = -1
		var old [4096]byte
		s.erase = func(s *simFlash, start, length int64) error {
			block = -1
			if length > 1 && !s.outside(start*4096, length*4096) {
				block = start + 1
				copy(old[:], s.mem[simProgram+block*4096:])
			}
			return goodErase(s, start, length)
		}
		s.read = func(s *simFlash, p []byte, off int64) (int, error) {
			n, err := goodRead(s, p, off)
			for i := range n {
				if at := off + int64(i); at/4096 == block {
					p[i] = old[at%4096]
				}
			}
			return n, err
		}
	}, "erase:erase", "size address"},
	{"first word lost", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			if len(p) > 4 {
				s.program(off+4, p[4:])
			}
			return len(p), nil
		})
	}, "aligned:data unaligned:data", "size"},
	{"first byte lost at odd addresses", 256, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			s.program(off+off&1, p[off&1:])
			return len(p), nil
		})
	}, "unaligned:data pieces:data end:data", "size erase address read aligned buffer bounds"},
	{"count of padded bytes", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			s.program(off, p)
			return (len(p) + 3) &^ 3, nil
		})
	}, "unaligned:count buffer:count pieces:count end:count", "size erase address read aligned bounds"},
	{"count of 0", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			s.program(off, p)
			return 0, nil
		})
	}, "aligned:count", "size erase bounds"},
	{"error after a good write", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			s.program(off, p)
			return len(p), errSim
		})
	}, "aligned:error", "size"},
	{"count larger than what an error left", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			if len(p) > 256 {
				return len(p), errSim
			}
			return goodWrite(s, p, off)
		})
	}, "aligned:error aligned:data", "size pieces"},
	{"padding is 0", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			s.program(off, append(p[:len(p):len(p)], make([]byte, -len(p)&3)...))
			return len(p), nil
		})
	}, "unaligned:neighbour buffer:neighbour pieces:neighbour", "size erase address read aligned"},
	{"start rounded down", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			s.program(off&^3, p)
			return len(p), nil
		})
	}, "unaligned:data unaligned:neighbour pieces:data end:data", "size erase address read aligned buffer bounds"},
	{"padding in the memory of the caller", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			s.program(off, appendPad(p, 4))
			return len(p), nil
		})
	}, "buffer:buffer", "size erase address read aligned unaligned pieces end bounds"},
	{"data changed in the memory of the caller", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			s.program(off, p)
			p[0] ^= 1
			return len(p), nil
		})
	}, "aligned:source buffer:source", "size erase bounds"},
	{"odd memory address", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			if &p[0] == &data[1] {
				p = data[0:len(p)]
			}
			s.program(off, p)
			return len(p), nil
		})
	}, "buffer:data", "size erase address read aligned unaligned pieces end bounds"},
	{"last byte refused", 4, func(s *simFlash) {
		s.write = func(s *simFlash, p []byte, off int64) (int, error) {
			if off+int64(len(p)) >= s.Size() {
				return 0, errSim
			}
			return goodWrite(s, p, off)
		}
	}, "end:error end:empty", "size unaligned pieces"},
	{"padded length checked at the end", 256, func(s *simFlash) {
		s.write = func(s *simFlash, p []byte, off int64) (int, error) {
			if s.outside(off, int64(len(p)+255)&^255) {
				return 0, errSim
			}
			return goodWrite(s, p, off)
		}
	}, "end:error", "size erase address read aligned buffer bounds"},
	{"no range check for writes", 4, func(s *simFlash) {
		s.write = func(s *simFlash, p []byte, off int64) (int, error) {
			s.program(int64(int32(off)), p)
			return len(p), nil
		}
	}, "bounds:no-error bounds:count", "size erase address read aligned unaligned buffer pieces end"},
	{"no range check for reads", 4, func(s *simFlash) {
		s.read = func(s *simFlash, p []byte, off int64) (int, error) {
			for i := range p {
				p[i] = s.mem[s.wrap(int64(int32(off))+int64(i))]
			}
			return len(p), nil
		}
	}, "bounds:no-error bounds:count", "size erase address read aligned unaligned buffer pieces end"},
	{"read returns less", 4, func(s *simFlash) {
		s.read = func(s *simFlash, p []byte, off int64) (int, error) {
			n, err := goodRead(s, p, off)
			return n / 2, err
		}
	}, "aligned:read", "size"},
	{"read writes behind p", 4, func(s *simFlash) {
		s.read = func(s *simFlash, p []byte, off int64) (int, error) {
			n, err := goodRead(s, p, off)
			for i := n; i < (n+3)&^3 && i < cap(p); i++ {
				p[:cap(p)][i] = 0
			}
			return n, err
		}
	}, "read:buffer", "size erase address aligned"},
	{"read stops after 256 bytes", 4, func(s *simFlash) {
		s.read = func(s *simFlash, p []byte, off int64) (int, error) {
			n, err := goodRead(s, p[:min(256, len(p))], off)
			if err == nil {
				n = len(p)
			}
			return n, err
		}
	}, "read:read", "size erase address aligned unaligned"},
	{"read into an odd memory address", 4, func(s *simFlash) {
		s.read = func(s *simFlash, p []byte, off int64) (int, error) {
			n, err := goodRead(s, p, off)
			if n > 1 && &p[0] == &data[1] {
				p[0], p[1] = p[1], p[0]
			}
			return n, err
		}
	}, "read:read", "size erase address aligned unaligned"},
	{"refused write erases the last block", 4, func(s *simFlash) {
		s.write = func(s *simFlash, p []byte, off int64) (int, error) {
			n, err := goodWrite(s, p, off)
			if err != nil {
				s.blank(s.Size()/4096-1, 1)
			}
			return n, err
		}
	}, "bounds:neighbour", "size erase address read aligned unaligned buffer pieces end"},
	{"refused write erases at the address modulo 1<<32", 4, func(s *simFlash) {
		s.write = func(s *simFlash, p []byte, off int64) (int, error) {
			n, err := goodWrite(s, p, off)
			if err != nil {
				s.blank(int64(uint32(off))/4096, 1)
			}
			return n, err
		}
	}, "bounds:neighbour", "size erase address read aligned unaligned buffer pieces end"},
	{"write of no bytes erases a block", 4, func(s *simFlash) {
		s.write = func(s *simFlash, p []byte, off int64) (int, error) {
			if len(p) == 0 {
				s.blank(off/4096, 1)
			}
			return goodWrite(s, p, off)
		}
	}, "end:neighbour", "size erase address read aligned unaligned buffer pieces bounds"},
	{"write erases the next block when it enters it", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			if last := (off + int64(len(p)) - 1) / 4096; last > off/4096 {
				s.blank(last, 1)
			}
			return goodWrite(s, p, off)
		})
	}, "aligned:neighbour unaligned:neighbour", "size erase address read buffer pieces end bounds"},
	{"write erases the first block when it leaves it", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			if (off+int64(len(p))-1)/4096 > off/4096 {
				s.blank(off/4096, 1)
			}
			return goodWrite(s, p, off)
		})
	}, "aligned:neighbour unaligned:neighbour", "size erase address read buffer pieces end bounds"},
	{"write at the start of a block erases it", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			if off%4096 == 0 {
				s.blank(off/4096, 1)
			}
			return goodWrite(s, p, off)
		})
	}, "erase:data address:data", "size read"},
	{"write up to the last byte erases the block", 4, eraseAtEnd,
		"end:neighbour", "size read aligned unaligned buffer pieces bounds"},
	{"refused erase erases the blocks in the range", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error {
			err := goodErase(s, start, length)
			for b := max(start, 0); err != nil && b < min(start+length, s.Size()/4096); b++ {
				s.blank(b, 1)
			}
			return err
		}
	}, "outside:neighbour", "size erase address read aligned unaligned buffer pieces end bounds"},
	{"refused erase erases at the address modulo 1<<32", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error {
			err := goodErase(s, start, length)
			if err != nil {
				s.blank(int64(uint32(start*4096))/4096, length)
			}
			return err
		}
	}, "outside:neighbour", "size erase address read aligned unaligned buffer pieces end bounds"},
	{"refused erase erases the last block", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error {
			err := goodErase(s, start, length)
			if err != nil {
				s.blank(s.Size()/4096-1, 1)
			}
			return err
		}
	}, "outside:neighbour", "size erase address read aligned unaligned buffer pieces end bounds"},
	{"no range check for erasing", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error {
			s.blank(start, length)
			return nil
		}
	}, "outside:no-error", "size erase address read aligned unaligned buffer pieces end bounds"},
	{"start not padded to a word", 4, func(s *simFlash) { s.write = wordWrite },
		"unaligned:error unaligned:count buffer:count buffer:buffer pieces:error pieces:count end:error",
		"size erase address read aligned bounds outside"},
	{"RP2040 before tinygo#7444", 256, func(s *simFlash) { s.write = rp2040Write },
		"unaligned:data unaligned:neighbour unaligned:count buffer:count buffer:buffer pieces:data pieces:count end:data end:neighbour end:count",
		"size erase address read aligned bounds outside"},
}

// smallBlockBugs run with erase blocks of 256 bytes.
var smallBlockBugs = []bug{
	{"write up to the last byte erases the last 256 bytes", 64, eraseAtEnd,
		"end:neighbour", "size read aligned unaligned buffer pieces bounds"},
}

// farBugs need a chip that is larger than 2 MB.
var farBugs = []bug{
	{"addresses modulo 2 MB", 4, func(s *simFlash) {
		s.read = func(s *simFlash, p []byte, off int64) (int, error) {
			if s.outside(off, int64(len(p))) {
				return 0, errSim
			}
			return goodRead(s, p, off%(2*mega))
		}
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			return goodWrite(s, p, off%(2*mega))
		})
		s.erase = func(s *simFlash, start, length int64) error {
			if s.outside(start*4096, length*4096) {
				return errSim
			}
			for b := start; b < start+length; b++ {
				s.blank(b%(2*mega/4096), 1)
			}
			return nil
		}
	}, "address:data", ""},
	{"erase hits 1 MB further too", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error {
			if start+length <= (largeSim-mega)/4096 {
				s.blank(start+mega/4096, length)
			}
			return goodErase(s, start, length)
		}
	}, "address:neighbour", ""},
	{"erase hits 1 MB before too", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error {
			if start >= mega/4096 && !s.outside(start*4096, length*4096) {
				s.blank(start-mega/4096, length)
			}
			return goodErase(s, start, length)
		}
	}, "address:neighbour", ""},
	{"write hits 1 MB further too", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			if off < largeSim-mega-4096 {
				s.program(off+mega, p)
			}
			return goodWrite(s, p, off)
		})
	}, "address:data", ""},
	{"writes from 1 to 2 MB are lost", 4, func(s *simFlash) {
		s.write = checked(func(s *simFlash, p []byte, off int64) (int, error) {
			if off >= mega && off < 2*mega {
				return len(p), nil
			}
			return goodWrite(s, p, off)
		})
	}, "address:data", ""},
	{"erase from 2 MB returns an error", 4, func(s *simFlash) {
		s.erase = func(s *simFlash, start, length int64) error {
			if start*4096 >= 2*mega {
				return errSim
			}
			return goodErase(s, start, length)
		}
	}, "address:erase", "size"},
}

// TestBugs checks that each bug is found by the right case with the right kind.
func TestBugs(t *testing.T) {
	for _, b := range bugs {
		testBug(t, b, smallSim, 4096)
	}
	for _, b := range smallBlockBugs {
		testBug(t, b, smallSim, 256)
	}
	for _, b := range farBugs {
		testBug(t, b, largeSim, 4096)
	}
}

func testBug(t *testing.T, b bug, size, eraseBlock int64) {
	run := func(t *testing.T, name string, empty bool) map[string]int {
		s := newSim(size, b.block, eraseBlock)
		s.empty = empty
		b.bug(s)
		return runCase(t, s, name, false)
	}
	t.Run(b.name, func(t *testing.T) {
		for _, w := range strings.Fields(b.want) {
			name, kind, _ := strings.Cut(w, ":")
			if kinds := run(t, name, false); kinds[kind] == 0 {
				t.Errorf("%s did not report %s, only %v", name, kind, kinds)
			}
			// These cases must not depend on the old content.
			if name == "erase" || name == "address" {
				if kinds := run(t, name, true); kinds[kind] == 0 {
					t.Errorf("%s did not report %s on an empty chip, only %v", name, kind, kinds)
				}
			}
		}
		for _, name := range strings.Fields(b.pass) {
			if kinds := run(t, name, false); len(kinds) > 0 {
				t.Errorf("%s must pass, but reported %v", name, kinds)
			}
		}
	})
}
