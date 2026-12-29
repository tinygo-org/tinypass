# I2C check

Hardware test for the TinyGo I2C controller driver of any board. Two boards are
wired together. The device under test (DUT) runs `dut/` and a peer (ATmega328P
Uno R3 / Nano R3 for 5 V DUTs, or RP2040 Raspberry Pi Pico for 3.3 V DUTs) runs
`peer/` in hardware I2C target mode at address `0x42`. The DUT reports results
to a host PC over its USB serial port.

## Setup

1. Connect `GND` to `GND` first. Do not connect `5V` or `3V3` between boards.
2. Add external pull-up resistors (for example 4.7 kΩ to the bus logic supply)
   on SDA and SCL. Internal pull-ups may be too weak for 400 kHz.
3. Wire the control UART, I2C bus, and stuck-bus fault pin:

   | Signal | DUT (UNO R4 / Nano R4) | Peer (Uno R3 / Nano R3, 5 V) | Peer (Pico RP2040, 3.3 V) |
   | --- | --- | --- | --- |
   | Control UART | `D1` TX, `D0` RX | `D0` RX, `D1` TX | `GP1` RX, `GP0` TX |
   | I2C (`I2C0`) | `A4` SDA, `A5` SCL | `A4` SDA, `A5` SCL | `GP4` SDA, `GP5` SCL |
   | Stuck bus | `A4` SDA | `D7` (open drain) | `GP7` (open drain) |

   3.3 V DUTs for the Pico peer:

   | Signal | XIAO (SAMD21) | Feather M4 (SAMD51) | Feather ESP32 V2 | Pico peer |
   | --- | --- | --- | --- | --- |
   | Control UART | `D6` TX, `D7` RX | `D1` TX, `D0` RX | `TX`, `RX` (`UART2`) | `GP1` RX, `GP0` TX |
   | I2C (`I2C0`) | `D4` SDA, `D5` SCL | `SDA`, `SCL` | `SDA`, `SCL` | `GP4` SDA, `GP5` SCL |
   | Stuck bus | `D4` SDA | `SDA` | `SDA` | `GP7` (open drain) |

   The Feather ESP32 V2 DUT drives `IO2` high to power its I2C pull-ups.

   Check that both boards use the same logic level or add a level shifter.
4. Flash each board. Disconnect `D0`/`D1` while flashing an Uno R3 or Nano R3
   peer because its USB bridge shares those pins.

   ```
   tinygo flash -target arduino -port <peer-port> ./i2ccheck/peer
   # or for a 3.3 V DUT using a Pico peer:
   tinygo flash -target pico ./i2ccheck/peer

   tinygo flash -target arduino-uno-r4-wifi -port <dut-port> ./i2ccheck/dut
   ```

5. Run the host program:

   ```
   go run ./i2ccheck -port <dut-usb-port> [-timeout 2m] [-reset] [-esp32-reset]
   ```

   Pass `-reset` to also run the `CPUReset` bus recovery test after the main
   suite.

   Pass `-esp32-reset` for a Feather ESP32 V2 DUT. The host resets the board
   through DTR and RTS at the start, and keeps both off otherwise. With both on
   the board reset itself during the stretch test. Do not use it with boards
   other than ESP32, since TinyGo USB CDC sends nothing while both are off.

## Output

The DUT prints these lines. The host program shows them as they arrive.

| Line | Meaning |
| --- | --- |
| `READY` | Waiting for a command from the host. Printed every second. |
| `RUN <group>` | A test group started. |
| `END <group> <n>ms` | The group finished. |
| `PASS <name> <detail>` | One check passed. |
| `FAIL <name> <detail>` | One check failed. |
| `# ...` | Notes or progress. Not a result. |
| `DONE` | All tests finished. |

The program exits 0 if no test failed, 1 if any failed, and 2 on timeout.

## Peer protocol

The peer runs a command server on its UART at 115200 baud while servicing TWI
target events at address `0x42`.
Commands arrive as frames, see
[Peer commands](../README.md#peer-commands).

| Command | Action |
| --- | --- |
| `P` | Reply `K`. |
| `S` | Reply `'S'`, `lastTxCount8`, `lastTxNack8`, `lastWriteCount8`. |
| `L` hold8 | Pull `D7` low if `hold != 0`, release to high-Z if `0`. Reply `K`. |
| `D` n8 | Disable TWI after `n` data bytes of the next write (`0` re-enables). Reply `K`. |
| `E` | Re-enable TWI target cleanly. Reply `K`. |
| `H` | Stretch SCL and shift `0x00` on the next read for the DUT reset test. Reply `K`. |
| `T` n8 | Stretch SCL for `n` × 10 ms before the first byte of the next read. Reply `K`. |
| `B` n8 | Reply `K`, then act as another controller: send START, hold SCL low for `n` ms, send STOP. |
| `R` | Reply `'R'`, repeated START count of the last transfer, or `0xFF` if unknown. |

Target register map at `0x42`: `0x00..0x0F` fixed ID bytes (`0xA0..0xAF`),
`0x10..0x2F` 32-byte read/write RAM, `0x30` last write byte count.

## What the tests verify

| Group | Checks |
| --- | --- |
| `ping` | Control UART wiring and peer response. |
| `100khz` | Address scan (`0x08..0x77`), 1/2/3/16-byte `ReadRegister` with peer NACK check, `WriteRegister` + `ReadRegister`, and repeated START `Tx`. With the Pico peer, `restart-detect` checks that the write and read of `Tx` are one transfer with one repeated START. |
| `400khz` | Same checks at 400 kHz. |
| `stuckbus` | Peer pulls SDA low on `D7`; `Configure` returns an error without hanging, then succeeds and reads after release. |
| `busdrop` | Peer drops off the bus mid-write; `WriteRegister` returns an error and the next `ReadRegister` recovers. |
| `stretch` | Peer stretches SCL for 1 s after the read address. `ReadRegister` returns an error before the stretch ends, and the next `ReadRegister` recovers. |
| `busy` | Peer acts as another controller holding the bus for 50 ms. `ReadRegister` waits for the STOP and reads correct data, or returns an error. The next `ReadRegister` recovers. |
| `reset-recovery` | With `-reset`, DUT resets mid-read via `machine.CPUReset` and `Configure` clears the bus after reboot. |

## Failure modes

| Failure | Likely cause |
| --- | --- |
| `FAIL ping` | Control UART wiring (`D0`/`D1` not crossed or no common ground), or peer not flashed. |
| `scan-*` slow or missing `0x42` | NACK polling loop is hitting the spin timeout instead of checking `NACKF`, or missing pull-ups. |
| `read1-*`, `read2-*`, or `read3-*` fails | Receive `WAIT`/`ACKBT`/`SP` sequence is off, or last byte was not NACKed. |
| `restart-*` fails | Repeated START (`RS`) did not clear `START` first or did not wait for `RS == 0`. |
| `restart-detect-*` fails with `restarts=0` | `Tx` sends STOP and a new START between the write and the read instead of a repeated START. |
| `400k` fails while `100k` passes | Pull-ups are too weak (add external 4.7 kΩ resistors) or 400 kHz bitrate settings are wrong. |
| `stuck-detect` hangs or succeeds | `Configure` does not check SDA before enabling IIC or does not fail when SDA stays low after 9 clocks. |
| `busdrop-recover` fails | Error path did not reset the peripheral or clear status flags. |
| `stretch-timeout` fails after about 1000 ms | A wait for the target has no timeout, so the driver hangs while SCL is held low. |
| `busy-wait` fails | The driver started a transfer while another controller owned the bus, or took more than 1 s. |
| `busy-recover` fails | The driver did not return to idle after the other controller sent STOP. |

## Peer limits

Only the Pico peer checks for repeated START. The ATmega328P reports STOP and
repeated START with the same status code `0xA0` (datasheet section 22.7.4), so
the Uno R3 peer skips `restart-detect` and keeps its register pointer across a
STOP. The Pico peer resets its register pointer on STOP, so `restart-*` also
fails there when a STOP splits a combined `Tx`.
