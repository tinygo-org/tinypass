# Flash check

Hardware test for `machine.Flash`. It needs one board and no wires. The board
runs `dut/` and the host program starts the test cases one by one over the USB
serial port.

The cases are made to find driver bugs. They go on after a failure and name
each kind of failure, so one run can show several bugs.

**The test erases data.** It uses erase blocks at the start, at the end and in
the middle of the range of `machine.Flash`. Files or settings that a program
stored there are lost. The `bounds` case also tries to write `0xff` just outside
this range. If the driver does not refuse it, plain NOR flash stays unchanged. This
does not hold for flash with ECC, as in some STM32 chips.

Boards without `machine.Flash`, such as AVR boards, do not build this test.

## Tested on

- Raspberry Pi Pico and Pico 2
- Adafruit Feather ESP32 V2, LilyGO T3 V1.6.1, NodeMCU ESP-32S
- ESP32-C3 Super Mini, Waveshare ESP32-C6-LCD-1.47
- Waveshare ESP32-S3-Touch-LCD-1.47 and ESP32-S3-DEV-KIT-N16R8
- Seeed XIAO (SAMD21)

This means that the test runs there. It does not mean that every case passes
with every TinyGo version.

On the Seeed XIAO with TinyGo cb36b80c, `unaligned`, `pieces` and `end` hang, and
`buffer` and `bounds` fail. The other cases pass. tinygo-org/tinygo#7603 fixes
these failures. An unaligned write causes a hard fault on this chip, and other
Cortex-M0 boards can hang in the same way. The 1200 baud reset does not work after
that. The XIAO has no reset button, so short its RST pads or replug the board.

SAMD51, nRF, STM32 and Teensy boards are not tested. The program builds for some
of them, but it never ran there, and cases may fail or hang. Have a way to flash
the board again before you try.

## Run

1. Flash the board. Use `tinygo flash`. On ESP32 chips it also stores the size
   of the flash chip in the image, which the driver needs to reach all of its range.

   ```
   tinygo flash -target pico2 ./flashcheck/dut
   ```

2. Run the host program:

   ```
   go run ./flashcheck -port <usb-port> [-esp32-reset] [-wrong] [case ...]
   ```

Without case names it runs all cases except `outside` and `constant`.

A case fails when the board restarts during it, when it takes longer than a
minute or when the port closes, for example because the board crashed. The host
then prints the last call that the board reported and goes on with the next
case. A case also fails when the board is not ready again after it. If the board
does not come back, the other cases do not run. At the end the program prints
which cases passed, failed and did not run.

Pass `-esp32-reset` for all ESP32 boards. The host then resets the board through
DTR and RTS after a crash, and keeps both off otherwise. Other boards that hang
need a manual reset.

Pass `-wrong` to check the test itself. Each case then expects one wrong value,
so every case must fail.

## Cases

| Case | Checks |
| --- | --- |
| `size` | `EraseBlockSize` is a power of two. `Size` is a multiple of `EraseBlockSize`, which is a multiple of `WriteBlockSize`. |
| `erase` | `EraseBlocks` with a length of 0, 1, 2 and 3 at both ends of the range, and with 5 and 17 at the end if the flash has more blocks than that. The erased blocks are `0xff` after it, and the blocks next to them do not change. Of 5 and 17 blocks, 4 held data and are checked. |
| `address` | Blocks 0, 1, 2, 4, 8 and so on, and the last one, hold different data. Writing or erasing one does not change the others. |
| `aligned` | Writes that start and end on a write block, up to 1100 bytes and across the border of two erase blocks. |
| `read` | `ReadAt` with up to 1100 bytes, at even and odd offsets and memory addresses. It changes no memory outside `p`. |
| `unaligned` | 113 writes with offsets and lengths around 4 byte words and 256 byte pages, one of them across the border of two erase blocks. |
| `buffer` | `WriteAt` does not change `p` or the memory after `len(p)`, and accepts `p` at an odd address. |
| `pieces` | A block of data written in pieces of 1, 3, 5 and 7 bytes, one after the other. |
| `end` | Writes that end at the last byte. Reads and writes of length 0, which must not change the flash. |
| `bounds` | `ReadAt` and `WriteAt` fail before, across and after the range, and at offset `1<<32`. The writes do not change the first block and the last 4096 bytes. |
| `outside` | `EraseBlocks` fails before, across and after the range, and for a negative length. It does not change the first block and the last 4096 bytes. |
| `constant` | `WriteAt` with a constant that is stored in the flash, then with the same data in RAM. |

Most cases use the last 4096 bytes of the range and compare all of them after
every write. Each case erases its part of the flash first and checks that it is
erased.

`outside` and `constant` run only when they are named:

```
go run ./flashcheck -port <usb-port> outside
```

**A driver without a range check can erase the program in `outside`**, or a
bootloader that is stored in the flash. A board with its bootloader in ROM, such
as RP2040, RP2350 and ESP32, can then be flashed again, maybe only with the
boot button. Other boards may need a debug probe. The case stops at the first
erase that is not refused or that changes data.
In TinyGo `6531f3e7`, `EraseBlocks` has no range check on SAMD21, SAMD51 and
STM32. tinygo-org/tinygo#7603 adds it for SAMD21.

With the flash drivers of TinyGo `d3408298`, `constant` hangs on Pico and
Pico 2. It did not return within 8 seconds, and a watchdog added for the
measurement restarted the board. It passes on the Feather ESP32 V2, LilyGO T3,
ESP32-C3, C6 and both S3 boards. On the Pico boards, `[]byte(s)` and `go:embed`
give data in RAM, so the case needs `unsafe` to write from the flash.

One run without failures erases 110 blocks on a 4 MB flash with erase blocks of
4096 bytes. The last block is erased 38 times, the others up to 8 times. With
erase blocks of 256 bytes and write blocks of 64 bytes it erases about 540
blocks, each of them up to 38 times. The test erases the last block again after
damage, so a driver with bugs can cause about 160 erases of it.

## What the test expects

`io.ReaderAt`, `io.WriterAt` and `machine.BlockDevice` leave some points open. A
failure in one of these is a difference from this list, and not always a bug.

- Erased flash is `0xff`. `BlockDevice` does not name a value. The STM32L0 erases
  to 0, so most cases fail there.
- `WriteAt` works at any offset and length. The comment on `WriteBlockSize` says
  that "non-aligned writes should always work correctly", but the one on
  `WriteAt` says that many devices need an alignment. `unaligned`, `buffer`,
  `pieces` and `end` depend on this.
- A write block can be written in several parts, as long as the bytes of each part
  are still erased. Only `pieces` depends on this. Some chips limit how often a
  block can be written after an erase, and can not pass it.
- `Size` is a multiple of `EraseBlockSize`, which is a multiple of
  `WriteBlockSize`. Only the power of two is documented.
- `EraseBlocks` and `WriteAt` with a length of 0 do nothing and return no error.
  `BlockDevice` does not name this case. `erase` and `end` depend on it.
- An access that is partly outside the range returns an error, also for a write.

A read that ends at the last byte may return `io.EOF`, as `io.ReaderAt` allows.

## Output

| Line | Meaning |
| --- | --- |
| `RUN <case>` | The case started. |
| `FAIL <case> <kind> <detail>` | One failure, with the call, its result and the first wrong byte. Only the first three of each kind are printed. |
| `# <case> failures: <kind>=<n> ...` | The number of failures of each kind. |
| `PASS <case> <detail>` | The case had no failure. |
| `SKIP <case> <detail>` | The flash is too small or its blocks are too large for this test. |
| `END <case> <failures> <n>ms` | The case finished. |

Offsets count from the start of `machine.Flash`.

| Kind | Meaning |
| --- | --- |
| `size` | The sizes do not fit together. |
| `setup` | The flash could not be erased before the test. Look at the `erase` case first. |
| `erase` | `EraseBlocks` returned an error or left bytes that are not `0xff`. |
| `error` | A valid write returned an error. |
| `no-error` | An access outside the range did not return an error. |
| `count` | `n` is wrong. It must be `len(p)` without an error, and never larger. |
| `data` | The written bytes are wrong. |
| `neighbour` | Bytes outside the write or outside the erased block changed. |
| `buffer` | Memory of the caller outside `p` changed. |
| `source` | The data in `p` changed. |
| `read` | A valid `ReadAt` failed or returned wrong bytes. |
| `empty` | A read or write of length 0 failed. |

The program exits 0 only if every case passed, 1 if not, and 2 for wrong
arguments or when cases did not run because the board does not answer. A skipped
case checked nothing, so it also gives 1.

## Limits

- The test reads back with `ReadAt` only. It does not check that the data is
  still there after a restart.
- Nothing else runs during the test, no interrupts and no second core.
- The USB controller of the ESP32-C3, C6 and S3 drops output when the host does not
  read it in time. A lost line can fail a case.
- `bounds` and `outside` look for changes only in the first block and in the last
  4096 bytes of the range.
- It compares the sizes with each other, not with the chip. A size that is too
  small is only visible in the `# size=` line.
- `address` uses only blocks at powers of two and the last one. No read or write
  is longer than 1100 bytes. The result of `EraseBlocks` is checked only for the
  lengths in the table.
- A board that restarts by itself after a case is not noticed.

## Adding a case

Add an entry to `Cases` in `checks/checks.go`. The host uses the same list, so
flash the board again. `checks/sim_test.go` runs the cases against a simulated
flash. Add a bug there that only the new case finds.
