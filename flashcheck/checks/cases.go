package checks

import (
	"strconv"
	"unsafe"
)

const pageSize = 256

func size(t *test) {
	t.print("# size=" + itoa(t.size) + " writeblock=" + itoa(t.writeBlock) + " eraseblock=" + itoa(t.eraseBlock))
	if t.wrong {
		t.size++
	}
	if t.size <= 0 || t.writeBlock <= 0 || t.eraseBlock <= 0 {
		t.fail("size", "a size is 0 or less")
		return
	}
	if t.size%t.eraseBlock != 0 {
		t.fail("size", "Size="+itoa(t.size)+" is not a multiple of EraseBlockSize="+itoa(t.eraseBlock))
	}
	if t.eraseBlock&(t.eraseBlock-1) != 0 {
		t.fail("size", "EraseBlockSize="+itoa(t.eraseBlock)+" is not a power of two")
	}
	if t.eraseBlock%t.writeBlock != 0 {
		t.fail("size", "EraseBlockSize="+itoa(t.eraseBlock)+" is not a multiple of WriteBlockSize="+itoa(t.writeBlock))
	}
}

// erase works on marked blocks at each end, so the result does not depend on
// the old content of the chip.
func erase(t *test) {
	for _, low := range []int64{0, t.size/t.eraseBlock - 4} {
		group := []int64{low, low + 1, low + 2, low + 3}
		t.written = t.written[:0]
		if !t.clearEach(group) {
			continue
		}
		for n := int64(0); n <= 3; n++ {
			if !t.mark(group) {
				break
			}
			start := low
			if low > 0 {
				start = low + 4 - max(n, 1)
			}
			if !t.eraseMarked(start, n, group) {
				break
			}
		}
	}
	t.eraseMany()
}

// eraseMany erases more blocks at the end. With 4096 byte blocks, 17 blocks are
// one block and 64 KB, see flash_range_erase in RP2350 datasheet 5.4.8.10.
func (t *test) eraseMany() {
	for _, n := range []int64{17, 5} {
		low := t.size/t.eraseBlock - n
		if low < 1 {
			t.print("# the flash is too small to erase " + itoa(n) + " blocks")
			continue
		}
		// Only 5 blocks hold data, so few blocks are erased twice.
		group := []int64{low - 1, low, low + 1, low + n/2 + 1, low + n - 1}
		t.written = t.written[:0]
		if t.clearEach(group) && t.mark(group) {
			t.eraseMarked(low, n, group)
		}
	}
}

// address uses blocks at powers of two and the last one. It finds addresses
// that lose a bit, and calls that also change a block far away.
func address(t *test) {
	last := t.size/t.eraseBlock - 1
	blocks := []int64{0}
	for b := int64(1); b < last; b *= 2 {
		blocks = append(blocks, b)
	}
	blocks = append(blocks, last)
	if !t.clearEach(blocks) {
		return
	}
	for _, b := range blocks {
		// This also writes the block of the last round again.
		if !t.mark(blocks) || !t.eraseMarked(b, 1, blocks) {
			return
		}
	}
}

func (t *test) clearEach(blocks []int64) bool {
	for _, b := range blocks {
		if !t.clearBlocks("erase", b, 1) {
			return false
		}
	}
	return true
}

// mark writes the first and last write block of each block that is erased, and
// checks all blocks after the last write.
func (t *test) mark(blocks []int64) bool {
	n := t.writeBlock
	for _, b := range blocks {
		first := b * t.eraseBlock
		if t.want(first) != erased {
			continue
		}
		// The last one comes first, to see if a write at the start erases the block.
		for _, off := range []int64{first + t.eraseBlock - n, first} {
			if t.want(off) != erased {
				continue // One write block fills the erase block.
			}
			if !t.writeMark(off) {
				return false
			}
		}
	}
	good := true
	for _, b := range blocks {
		if bad, where := t.diff(b*t.eraseBlock, t.eraseBlock); bad > 0 {
			t.fail("data", "block "+itoa(b)+" has "+itoa(bad)+" wrong bytes after writes to this and other blocks, first "+where)
			good = false
		}
	}
	return good
}

// writeMark writes one write block and leaves the check to the caller.
func (t *test) writeMark(off int64) bool {
	t.seed++
	t.writes++
	call := "WriteAt off=" + hex(off) + " len=" + itoa(t.writeBlock)
	t.progress(call)
	if _, err := t.flash.WriteAt(load(0, int(t.writeBlock), 0, t.seed), off); err != nil {
		t.fail("error", call+" err="+errText(err))
		return false
	}
	t.written = append(t.written, region{off, t.writeBlock, t.seed})
	return true
}

// fill erases block 0 and the area and writes data into each block, so that an
// erase shows. The bytes that bounds writes in the range stay erased.
func (t *test) fill() bool {
	wrong := t.wrong
	t.wrong = false
	defer func() { t.wrong = wrong }()
	if !t.clear() || !t.clearBlocks("setup", 0, 1) || !t.writeMark(t.eraseBlock-t.writeBlock) {
		return false
	}
	for off := t.area; off < t.size; off += t.eraseBlock {
		if !t.writeMark(off) {
			return false
		}
	}
	return t.unchanged("data", "writes to these blocks")
}

// unchanged checks block 0 and the area after a call that must not change them.
func (t *test) unchanged(kind, call string) bool {
	good := true
	for _, r := range [][2]int64{{0, t.eraseBlock}, {t.area, areaSize}} {
		if bad, where := t.diff(r[0], r[1]); bad > 0 {
			t.fail(kind, itoa(bad)+" bytes are wrong after "+call+", first "+where)
			good = false
		}
	}
	return good
}

// eraseMarked erases n blocks and checks all the given blocks.
func (t *test) eraseMarked(start, n int64, blocks []int64) bool {
	result := "EraseBlocks start=" + itoa(start) + " len=" + itoa(n)
	if err := t.eraseBlocks(start, n); err != nil {
		t.fail("erase", result+" err="+errText(err))
		return false
	}
	kept := t.written[:0]
	for _, r := range t.written {
		if b := r.off / t.eraseBlock; b < start || b >= start+n {
			kept = append(kept, r)
		}
	}
	t.written = kept
	good := true
	for _, b := range blocks {
		bad, where := t.diff(b*t.eraseBlock, t.eraseBlock)
		if bad == 0 {
			continue
		}
		good = false
		if b >= start && b < start+n {
			t.fail("erase", result+" left "+itoa(bad)+" bytes of block "+itoa(b)+" not erased, first "+where)
		} else {
			t.fail("neighbour", result+" changed "+itoa(bad)+" bytes of block "+itoa(b)+", first "+where)
		}
	}
	return good
}

// writer places writes one after the other in fresh pages of the area.
type writer struct {
	*test
	next  int64
	stale bool
}

func (t *test) newWriter() *writer {
	return &writer{test: t, stale: true}
}

// put writes n bytes from data[at:], start bytes after a page boundary. It
// erases the area when it is full, or when the last write damaged it.
func (w *writer) put(start, n, at, spare int) bool {
	align := max(pageSize, w.writeBlock)
	pages := (int64(start+n) + align - 1) &^ (align - 1)
	if w.stale || w.next+pages > areaSize {
		if !w.clear() {
			return false
		}
		w.next = 0
	}
	w.seed++
	p := load(at, n, spare, w.seed)
	off := w.area + w.next + int64(start)
	clean, _ := w.write(p, off, w.seed)
	w.stale = !clean
	w.checkCaller("WriteAt off="+hex(off)+" len="+strconv.Itoa(n), at, n, w.seed)
	w.next += pages
	return true
}

func aligned(t *test) {
	w := t.newWriter()
	block := int(t.writeBlock)
	page := max(pageSize, block)
	for _, c := range [][2]int{
		{0, block}, {page - block, block}, {0, page}, {0, maxWrite / block * block},
		{page - block, 2 * block}, {page - block, maxWrite / block * block},
	} {
		if c[1] > 0 && c[1] <= maxWrite && !w.put(c[0], c[1], 0, 0) {
			return
		}
	}
	t.cross(0)
}

// cross writes from one erase block into the next one, shift bytes after a
// write block. If the flash is large enough, it does so 64 KB before the end.
func (t *test) cross(shift int64) {
	border := (t.size - 64<<10) / t.eraseBlock * t.eraseBlock
	if border < maxWrite {
		border = (t.size - maxWrite) / t.eraseBlock * t.eraseBlock
	}
	half := maxWrite / 2 / t.writeBlock * t.writeBlock
	t.area = (border - half) / t.eraseBlock * t.eraseBlock
	t.areaEnd = (border + half + t.eraseBlock - 1) / t.eraseBlock * t.eraseBlock
	if !t.clear() {
		return
	}
	// Data at both ends of the area shows if the write erases one of the blocks.
	for _, off := range []int64{t.area, t.areaEnd - t.writeBlock} {
		free := off+t.writeBlock <= border-half || off >= border+half
		if free && !t.writeNeighbour(off) {
			return
		}
	}
	t.seed++
	t.write(load(0, int(2*half-shift), 0, t.seed), border-half+shift, t.seed)
}

// writeNeighbour writes one write block that the next write must not change. It
// clears the area again if this fails.
func (t *test) writeNeighbour(off int64) bool {
	t.seed++
	clean, _ := t.write(load(0, int(t.writeBlock), 0, t.seed), off, t.seed)
	return clean || t.clear()
}

// read reads one long region with many lengths and offsets into even and odd
// memory addresses.
func read(t *test) {
	if !t.clear() {
		return
	}
	length := maxWrite / int(t.writeBlock) * int(t.writeBlock)
	if clean, err := t.write(load(0, length, 0, 1), t.area, 1); !clean || err != nil {
		return
	}
	for _, start := range []int64{0, 1, 2, 3, 253} {
		for _, n := range []int{1, 3, 4, 255, 256, 257, maxWrite} {
			t.readInto(0, n, t.area+start)
			t.readInto(1, n, t.area+start)
		}
	}
}

func (t *test) readInto(at, length int, off int64) {
	for i := range data {
		data[i] = guard
	}
	call := "ReadAt off=" + hex(off) + " len=" + strconv.Itoa(length) + " odd=" + strconv.FormatBool(at == 1)
	t.progress(call)
	n, err := t.readAt(data[at:at+length], off)
	result := call + " n=" + strconv.Itoa(n) + " err=" + errText(err)
	if n != length || err != nil {
		t.fail("read", result)
		return
	}
	for i, got := range data {
		want, kind := byte(guard), "buffer"
		if i >= at && i < at+length {
			want, kind = t.want(off+int64(i-at)), "read"
		}
		if got != want {
			t.fail(kind, result+" at p["+strconv.Itoa(i-at)+"] want="+hex(int64(want))+" got="+hex(int64(got)))
			return
		}
	}
}

func unaligned(t *test) {
	w := t.newWriter()
	for _, start := range []int{0, 1, 2, 3, 4, 5, 250, 252, 253, 254, 255} {
		for _, n := range []int{1, 2, 3, 4, 5, 8, 255, 256, 257, 513} {
			if !w.put(start, n, 0, 0) {
				return
			}
		}
	}
	t.cross(1)
}

func buffer(t *test) {
	w := t.newWriter()
	block := int(t.writeBlock)
	for _, n := range []int{1, 2, 3, 5, block - 1, block, block + 1} {
		// Odd addresses in memory, and room after len(p) up to a full block.
		if n > 0 && (!w.put(0, n, 0, block) || !w.put(0, n, 1, block)) {
			return
		}
	}
}

func pieces(t *test) {
	const span = 2*pageSize + 8
	for i, size := range []int64{1, 3, 5, 7} {
		if !t.clear() {
			return
		}
		seed := i + 1
		for done := int64(0); done < span; done += size {
			p := load(0, int(size), 0, 0)
			for j := range p {
				p[j] = pattern(seed, int(done)+j)
			}
			if clean, err := t.write(p, t.area+done, seed); !clean || err != nil {
				break
			}
		}
	}
}

func end(t *test) {
	for _, n := range []int{1, 2, 3, 5, int(t.writeBlock), pageSize + 2, maxWrite - 1} {
		if !t.clear() {
			return
		}
		// Data in the last block shows if the write erases it. A longer write needs
		// the whole block, so the data is further in front.
		off := max(t.area, t.size-t.eraseBlock)
		if off+t.writeBlock > t.size-int64(n) {
			off = t.area
		}
		if !t.writeNeighbour(off) {
			return
		}
		t.seed++
		t.write(load(0, n, 0, t.seed), t.size-int64(n), t.seed)
	}
	if !t.fill() {
		return
	}
	for _, off := range []int64{0, t.area + 1, t.size} {
		t.empty("WriteAt", t.flash.WriteAt, off)
		t.empty("ReadAt", t.readAt, off)
	}
	t.unchanged("neighbour", "a call with len=0")
}

func (t *test) empty(name string, call func([]byte, int64) (int, error), off int64) {
	for _, p := range [][]byte{nil, data[:0]} {
		t.progress(name + " off=" + hex(off) + " len=0")
		if n, err := call(p, off); n != 0 || err != nil {
			t.fail("empty", name+" off="+hex(off)+" len=0 n="+strconv.Itoa(n)+" err="+errText(err)+" want n=0 err=nil")
		}
	}
}

// bounds writes only 0xff, which leaves plain NOR flash unchanged if the driver
// does not refuse the write. In front of the range it writes whole write blocks.
func bounds(t *test) {
	filled := false
	for _, c := range [][2]int64{
		{t.size, 1}, {t.size - 1, 2}, {t.size - 4, 300}, {t.size + t.eraseBlock, 4},
		{-t.writeBlock, t.writeBlock}, {-t.writeBlock, 2 * t.writeBlock}, {1 << 32, t.writeBlock},
	} {
		// Fill again after damage, so that every write is checked.
		if !filled && !t.fill() {
			return
		}
		inside := int64(0)
		if c[0] >= 0 && c[0] < t.size {
			inside = t.size - c[0]
		}
		p := data[:c[1]]
		for i := range p {
			p[i] = erased
		}
		where := " off=" + hex(c[0]) + " len=" + itoa(c[1])
		t.progress("WriteAt" + where)
		n, err := t.flash.WriteAt(p, c[0])
		t.outOfRange("WriteAt", c, n, err, inside)
		filled = t.unchanged("neighbour", "WriteAt"+where)
		t.progress("ReadAt" + where)
		n, err = t.flash.ReadAt(p, c[0])
		t.outOfRange("ReadAt", c, n, err, inside)
	}
}

func (t *test) outOfRange(name string, c [2]int64, n int, err error, inside int64) {
	result := name + " off=" + hex(c[0]) + " len=" + itoa(c[1]) + " n=" + strconv.Itoa(n) + " err=" + errText(err)
	if err == nil {
		t.fail("no-error", result+" want an error, size="+hex(t.size))
	}
	if n < 0 || int64(n) > inside {
		t.fail("count", result+" want n<="+itoa(inside))
	}
}

// outside stops at the first erase that is not refused or changes data, because
// the next one may erase the program.
func outside(t *test) {
	if !t.fill() {
		return
	}
	blocks := t.size / t.eraseBlock
	for _, c := range [][2]int64{{blocks, 1}, {blocks - 1, 2}, {1 << 32 / t.eraseBlock, 1}, {-1, 1}, {0, -1}} {
		call := "EraseBlocks start=" + itoa(c[0]) + " len=" + itoa(c[1])
		t.progress(call)
		if err := t.flash.EraseBlocks(c[0], c[1]); err == nil {
			t.fail("no-error", call+" err=nil want an error, blocks="+itoa(blocks))
			return
		}
		if !t.unchanged("neighbour", call) {
			return
		}
	}
}

const (
	line64  = "This constant stays in the flash, and WriteAt gets it from there"
	line256 = line64 + line64 + line64 + line64
	text    = line256 + line256
)

// constant writes text from where the compiler stored it, then from RAM.
// The program reads text only after the first write.
func constant(t *test) {
	if !t.clear() {
		return
	}
	p := unsafe.Slice(unsafe.StringData(text), len(text)/int(t.writeBlock)*int(t.writeBlock))
	t.print("# constant at " + hex(int64(uintptr(unsafe.Pointer(&p[0])))))
	t.writeText("constant", p, t.area)
	t.writeText("RAM", data[:copy(data[:], p)], t.area+int64(len(text)))
}

func (t *test) writeText(source string, p []byte, off int64) {
	call := "WriteAt off=" + hex(off) + " len=" + strconv.Itoa(len(p)) + " from " + source
	t.progress(call)
	n, err := t.flash.WriteAt(p, off)
	t.writes++
	result := call + " n=" + strconv.Itoa(n) + " err=" + errText(err)
	if n != len(p) || err != nil {
		t.fail("error", result)
		return
	}
	got := data[maxWrite:][:len(p)]
	t.progress("ReadAt off=" + hex(off) + " len=" + strconv.Itoa(len(p)))
	if n, err := t.readAt(got, off); err != nil || n != len(got) {
		t.fail("read", "ReadAt off="+hex(off)+" n="+strconv.Itoa(n)+" err="+errText(err))
		return
	}
	for i := range got {
		want := text[i]
		if t.wrong {
			t.wrong = false
			want ^= 1
		}
		if got[i] != want {
			t.fail("data", result+" first at "+hex(off+int64(i))+" want="+hex(int64(want))+" got="+hex(int64(got[i])))
			return
		}
	}
}
