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
- [uartstress](uartstress/README.md): two boards wired UART to UART. Stresses
  the UART driver with many baud rates, long streams, sleep, reconfiguration,
  GC and USB load.
- [usbstall](usbstall/README.md): a board that prints over USB while the host
  stops reading, closes the port, toggles DTR, changes the line coding or
  floods it with data. Checks that the board keeps running and the data stays
  clean.

Each directory has its own README with the wiring, flash commands and flags.

## Requirements

- Go, to build and run the host programs
- TinyGo, to build and flash the device programs
- The flashing tool for the board, or the emulator for the target

Run a test from the repository root, for example

    go run ./qbs -target pico

## License

See [LICENSE](LICENSE).
