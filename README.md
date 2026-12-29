# tinypass

Tests for TinyGo that run on real boards and emulators. Each test is a pair of
programs. One runs on the device and is built with TinyGo. The other runs on
the host, is built with the standard Go compiler, flashes or starts the device
program, talks to it over a serial port and checks the results.

The tests find problems that the unit tests in the TinyGo repository cannot,
such as a clock that runs slow, a UART that drops bytes at a high baud rate,
or a USB console that hangs when the host stops reading.

## Tests

- [qbs](qbs/README.md): quick, broad, shallow tests for one connected board,
  an emulator, or a native binary. Covers timing, computation compared with
  the host, the garbage collector and the serial console.
- [flashcheck](flashcheck/README.md): one board, no wires. Erases, writes and
  reads `machine.Flash` at block, page and word boundaries and at the end of the
  range, and goes on after a crash. It erases data stored in the flash.
- [uartstress](uartstress/README.md): two boards wired UART to UART. Stresses
  the UART driver with many baud rates, long streams, sleep, reconfiguration,
  GC and USB load.
- [usbstall](usbstall/README.md): a board that prints over USB while the host
  stops reading, closes the port, toggles DTR, changes the line coding or
  floods it with data. Checks that the board keeps running and the data stays
  clean.
- [pwmcheck](pwmcheck/README.md): a board wired to a peer that measures its
  PWM output. Checks duty cycle, 0% and 100% levels, inverting, frequency,
  `SetPeriod` and how quickly a new duty cycle takes effect.
- [spicheck](spicheck/README.md): a board wired to an SPI target peer. Checks
  all four SPI modes, bit order, the `Tx` and `Transfer` calls, chip select,
  baud rate changes and the SCK frequency.
- [i2ccheck](i2ccheck/README.md): a board wired to an I2C target peer. Checks
  scans, register reads and writes and repeated START at 100 and 400 kHz, and
  recovery from a stuck bus, a dropped peer, clock stretching and a busy bus.
- [i2scheck](i2scheck/README.md): a board wired to a Pico that captures or
  drives the I2S bus. Checks clock rates, stereo and mono data, channel order,
  receive mode, external clock, bit alignment, data formats and streaming.
- [gpiocheck](gpiocheck/README.md): a board wired to a peer that drives pulses
  and times edge responses. Checks rising, falling and toggle interrupts,
  disabling, reconfiguring, dual channels, shared channel conflicts, latency,
  short pulses and load with UART and console traffic.

Each directory has its own README with the wiring, flash commands and flags.

## Peer commands

The DUT sends each command to its peer as a frame: `0xA5`, the argument
count, the command byte, the arguments, and a CRC-8 (polynomial `0x07`) of the
count, command and arguments. The peer drops bytes outside a valid frame, so
boot text on the link, such as the ESP32 ROM log, cannot run a command.
Replies are not framed. `internal/frame` has the encoder and the parser.

Flash the peer and the DUT from the same revision. A peer built before frames
does not answer, and the DUT reports that the ping failed.

## Requirements

- Go, to build and run the host programs
- TinyGo, to build and flash the device programs
- The flashing tool for the board, or the emulator for the target

Run a test from the repository root, for example

    go run ./qbs -target pico

## License

See [LICENSE](LICENSE).
