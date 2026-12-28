// Package checks holds the flash test cases. It does not import machine, so
// the same code runs on the device and against a simulated flash on the host.
package checks

import (
	"io"
	"strconv"
	"time"
)

// Flash is the part of machine.BlockDevice that the cases use.
type Flash interface {
	ReadAt(p []byte, off int64) (n int, err error)
	WriteAt(p []byte, off int64) (n int, err error)
	Size() int64
	WriteBlockSize() int64
	EraseBlockSize() int64
	EraseBlocks(start, length int64) error
}

// Case is one test. The host starts each case by name.
type Case struct {
	Name string
	Info string
	// OnRequest cases can erase the running program or hang the board.
	OnRequest bool
	run       func(t *test)
}

// Cases lists all cases in the order in which the host runs them.
var Cases = []Case{
	{"size", "the sizes fit together", false, size},
	{"erase", "erasing 0 to 3, 5 and 17 blocks, and only these", false, erase},
	{"address", "blocks far apart do not affect each other", false, address},
	{"aligned", "writes that start and end on a write block", false, aligned},
	{"read", "reads of many lengths, and only into p", false, read},
	{"unaligned", "writes around 4 byte words and 256 byte pages", false, unaligned},
	{"buffer", "the memory of the caller stays unchanged", false, buffer},
	{"pieces", "many small writes one after the other", false, pieces},
	{"end", "writes up to the last byte, and writes of length 0", false, end},
	{"bounds", "reads and writes outside the range fail", false, bounds},
	{"outside", "erasing outside the range fails", true, outside},
	{"constant", "writing data that is stored in the flash", true, constant},
}

const (
	// areaSize is how much flash the write cases use at the end of the range.
	areaSize = 4096
	// maxWrite is the longest write, more than 1024 bytes and four 256 byte pages.
	maxWrite = 1100
	// maxSpare is the memory after the data that is watched for changes.
	maxSpare = 512
	guard    = 0x55
	erased   = 0xff
	// maxPrinted limits the lines for each kind of failure in one case.
	maxPrinted = 3
)

// region is a range of the flash that holds pattern bytes.
type region struct {
	off, len int64
	seed     int
}

type kindCount struct {
	kind string
	n    int
}

type test struct {
	flash Flash
	print func(string)
	name  string

	size, writeBlock, eraseBlock int64
	// The write cases compare the flash from area to areaEnd.
	area, areaEnd int64

	// written is what the area must hold. Everything else is erased.
	written []region
	seed    int
	writes  int
	erases  int64
	kinds   []kindCount
	skipped bool

	// wrong makes the next comparison expect a wrong value.
	wrong bool
}

// Static buffers keep the heap use of the test itself small.
var (
	data  [maxWrite + maxSpare + 1]byte
	chunk [256]byte
)

// pattern never returns 0xff, and bytes 4 or 256 apart differ.
func pattern(seed, i int) byte {
	return byte(1 + (seed*37+i)%251)
}

func itoa(v int64) string {
	return strconv.FormatInt(v, 10)
}

func hex(v int64) string {
	if v < 0 {
		return "-0x" + strconv.FormatInt(-v, 16)
	}
	return "0x" + strconv.FormatInt(v, 16)
}

func errText(err error) string {
	if err == nil {
		return "nil"
	}
	return strconv.Quote(err.Error())
}

// fail counts a failure and prints the first ones of each kind.
func (t *test) fail(kind, detail string) {
	i := 0
	for i < len(t.kinds) && t.kinds[i].kind != kind {
		i++
	}
	if i == len(t.kinds) {
		t.kinds = append(t.kinds, kindCount{kind: kind})
	}
	t.kinds[i].n++
	if t.kinds[i].n <= maxPrinted {
		t.print("FAIL " + t.name + " " + kind + " " + detail)
	}
}

// Run runs one case and returns its number of failures. With wrong set, the
// case expects one wrong value and must fail.
func Run(c Case, flash Flash, print func(string), wrong bool) int {
	t := &test{
		flash: flash, print: print, name: c.Name, wrong: wrong,
		size: flash.Size(), writeBlock: flash.WriteBlockSize(), eraseBlock: flash.EraseBlockSize(),
	}
	t.area, t.areaEnd = t.size-areaSize, t.size
	start := time.Now()
	print("RUN " + c.Name)
	switch {
	case c.Name == "size":
		c.run(t)
	case t.size <= 0 || t.writeBlock <= 0 || t.eraseBlock <= 0:
		t.fail("setup", "the flash reports a size of 0 or less, see the size case")
	case t.size < 2*areaSize || t.size < 4*t.eraseBlock || t.writeBlock > maxSpare:
		t.skipped = true
		print("SKIP " + c.Name + " needs " + itoa(2*areaSize) + " bytes, 4 erase blocks and write blocks of at most " + itoa(maxSpare) + " bytes")
	default:
		c.run(t)
	}

	fails := 0
	total := ""
	for _, k := range t.kinds {
		fails += k.n
		total += " " + k.kind + "=" + strconv.Itoa(k.n)
	}
	counts := itoa(int64(t.writes)) + " writes, " + itoa(t.erases) + " blocks erased"
	if fails > 0 {
		print("# " + c.Name + " failures:" + total + ", " + counts)
	} else if !t.skipped {
		print("PASS " + c.Name + " " + counts)
	}
	print("END " + c.Name + " " + strconv.Itoa(fails) + " " + itoa(time.Since(start).Milliseconds()) + "ms")
	return fails
}

// Progress starts the line that the board prints before each read, write and erase.
// Reads that check a longer range share one line.
const Progress = "# progress "

func (t *test) progress(next string) {
	t.print(Progress + next)
}

func (t *test) eraseBlocks(start, length int64) error {
	t.progress("EraseBlocks start=" + itoa(start) + " len=" + itoa(length))
	t.erases += length
	return t.flash.EraseBlocks(start, length)
}

// want returns the byte that the flash must hold at off.
func (t *test) want(off int64) byte {
	for _, r := range t.written {
		if off >= r.off && off < r.off+r.len {
			return pattern(r.seed, int(off-r.off))
		}
	}
	return erased
}

// readAt allows io.EOF for a full read that ends at the end of the range, as
// io.ReaderAt does.
func (t *test) readAt(p []byte, off int64) (int, error) {
	n, err := t.flash.ReadAt(p, off)
	if err == io.EOF && n == len(p) && off+int64(n) == t.size {
		err = nil
	}
	return n, err
}

// diff compares [off, off+length) with what was written. It returns the number
// of wrong bytes and describes the first one.
func (t *test) diff(off, length int64) (bad int64, first string) {
	if length > 0 {
		t.progress("ReadAt from " + hex(off) + " to " + hex(off+length))
	}
	for length > 0 {
		p := chunk[:min(length, int64(len(chunk)))]
		for i := range p {
			p[i] = guard
		}
		n, err := t.readAt(p, off)
		if n != len(p) || err != nil {
			t.fail("read", "ReadAt off="+hex(off)+" len="+strconv.Itoa(len(p))+" returned n="+strconv.Itoa(n)+" err="+errText(err))
			return length, "at " + hex(off) + " not readable"
		}
		for i, got := range p {
			at := off + int64(i)
			want := t.want(at)
			if t.wrong {
				t.wrong = false
				want ^= 1
			}
			if got != want {
				if bad == 0 {
					first = "at " + hex(at) + " want=" + hex(int64(want)) + " got=" + hex(int64(got))
				}
				bad++
			}
		}
		off += int64(len(p))
		length -= int64(len(p))
	}
	return bad, first
}

// clear erases the area and checks it. The case can not go on if it fails.
func (t *test) clear() bool {
	t.written = t.written[:0]
	first := t.area / t.eraseBlock
	return t.clearBlocks("setup", first, t.areaEnd/t.eraseBlock-first)
}

// clearBlocks erases blocks that no region of t.written uses and checks them.
func (t *test) clearBlocks(kind string, start, count int64) bool {
	result := "EraseBlocks start=" + itoa(start) + " len=" + itoa(count)
	if err := t.eraseBlocks(start, count); err != nil {
		t.fail(kind, result+" err="+errText(err))
		return false
	}
	// Keep the wrong value for a check of the case itself.
	wrong := t.wrong
	t.wrong = false
	bad, where := t.diff(start*t.eraseBlock, count*t.eraseBlock)
	t.wrong = wrong
	if bad > 0 {
		t.fail(kind, result+" left "+itoa(bad)+" bytes not erased, first "+where)
	}
	return bad == 0
}

// load fills data[at:at+n+spare] with a pattern and guard bytes and returns
// the slice to write. Its capacity ends after the spare bytes.
func load(at, n, spare, seed int) []byte {
	for i := range data {
		data[i] = guard
	}
	p := data[at : at+n : at+n+spare]
	for i := range p {
		p[i] = pattern(seed, i)
	}
	return p
}

// checkCaller checks that a write left the memory of the caller unchanged.
func (t *test) checkCaller(call string, at, n, seed int) {
	for i, got := range data {
		want, kind := byte(guard), "buffer"
		if i >= at && i < at+n {
			want, kind = pattern(seed, i-at), "source"
		}
		if got != want {
			t.fail(kind, call+" changed the memory of the caller at p["+strconv.Itoa(i-at)+"] want="+hex(int64(want))+" got="+hex(int64(got)))
			return
		}
	}
}

// write writes p at off and checks the result, the data and the rest of the
// area. clean is false if the area does not hold what it should.
func (t *test) write(p []byte, off int64, seed int) (clean bool, err error) {
	length := int64(len(p))
	call := "WriteAt off=" + hex(off) + " len=" + itoa(length)
	t.progress(call)
	n, err := t.flash.WriteAt(p, off)
	t.writes++
	result := call + " n=" + strconv.Itoa(n) + " err=" + errText(err)

	done := length
	if err != nil {
		t.fail("error", result)
		// A failed write must still have written the n bytes that it reports.
		done = max(0, min(int64(n), length))
	}
	if n < 0 || int64(n) > length || err == nil && int64(n) != length {
		t.fail("count", result+" want n="+itoa(length))
	}

	if last := len(t.written) - 1; last >= 0 && t.written[last].seed == seed {
		t.written[last].len += done
	} else {
		t.written = append(t.written, region{off, done, seed})
	}
	badData, where := t.diff(off, done)
	if badData > 0 {
		t.fail("data", result+" wrong bytes="+itoa(badData)+" first "+where)
	}
	bad, where := t.diff(t.area, off-t.area)
	if after, w := t.diff(off+length, t.areaEnd-off-length); after > 0 {
		bad += after
		if where == "" {
			where = w
		}
	}
	if bad > 0 {
		t.fail("neighbour", result+" changed "+itoa(bad)+" bytes outside, first "+where)
	}
	left, _ := t.diff(off+done, length-done)
	return badData+bad+left == 0, err
}
