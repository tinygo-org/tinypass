# SPI check

Hardware test for the TinyGo SPI controller driver of any board. Two boards are
wired together. The device under test (DUT) runs `dut/` and a peer (ATmega328P
Uno R3 / Nano R3 for 5 V DUTs, or RP2040 Raspberry Pi Pico for 3.3 V DUTs) runs
`peer/` in SPI target mode. The DUT reports results to a host PC over its USB
serial port.

## Setup

1. Connect `GND` to `GND` first. Do not connect `5V` or `3V3` between boards.
2. Wire the control UART and SPI bus between the DUT and the peer:

   | Signal | DUT (UNO R4 / Nano R4) | Peer (Uno R3 / Nano R3, 5 V) | Peer (Pico RP2040, 3.3 V) |
   | --- | --- | --- | --- |
   | Control UART | `D1` TX, `D0` RX | `D0` RX, `D1` TX | `GP1` RX, `GP0` TX |
   | SPI | `D13` SCK, `D11` SDO, `D12` SDI, `D10` CS | `D13` SCK, `D11` MOSI, `D12` MISO, `D10` SS | `GP18` SCK, `GP19` MOSI, `GP16` MISO, `GP17` CS |

   Feather ESP32 V2 DUT for the Pico peer:

   | Signal | Feather ESP32 V2 | Pico peer |
   | --- | --- | --- |
   | Control UART | `TX`, `RX` (`UART2`) | `GP1` RX, `GP0` TX |
   | SPI (`SPI2`) | `SCK`, `MO` SDO, `MI` SDI, `33` CS | `GP18` SCK, `GP19` MOSI, `GP16` MISO, `GP17` CS |

   Pico or Pico 2 DUT for the Pico peer:

   | Signal | Pico / Pico 2 | Pico peer |
   | --- | --- | --- |
   | Control UART | `GP0` TX, `GP1` RX (`UART0`) | `GP1` RX, `GP0` TX |
   | SPI (`SPI0`) | `GP18` SCK, `GP19` SDO, `GP16` SDI, `GP17` CS | `GP18` SCK, `GP19` MOSI, `GP16` MISO, `GP17` CS |

   Check that both boards use the same logic level or add a level shifter.
3. Flash each board. Disconnect `D0`/`D1` while flashing an Uno R3 or Nano R3
   peer because its USB bridge shares those pins.

   ```
   tinygo flash -target arduino -port <peer-port> ./spicheck/peer
   # or for a 3.3 V DUT using a Pico peer:
   tinygo flash -target pico ./spicheck/peer

   tinygo flash -target arduino-uno-r4-wifi -port <dut-port> ./spicheck/dut
   ```

4. Run the host program:

   ```
   go run ./spicheck -port <dut-usb-port> [-timeout 2m]
   ```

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

The peer runs a command server on its UART at 115200 baud. Values are little
endian.
Commands arrive as frames, see
[Peer commands](../README.md#peer-commands).

| Command | Action |
| --- | --- |
| `P` | Reply `K`. |
| `X` mode8 lsb8 count16 rxSeed8 txSeed8 | Configure SPI target, preload first reply byte, reply `K`, exchange up to `count` bytes while `SS` is low, then reply `'X'`, `got16`, `wrong16`. |
| `R` count16 | Reply `K`, count SCK rising edges and elapsed 16 MHz Timer1 ticks while `SS` is low, then reply `'R'`, `edges32`, `ticks32`. |

## What the tests verify

| Group | Checks |
| --- | --- |
| `ping` | Control UART wiring and peer response. |
| `modes` | All four SPI modes (0 to 3), MSB-first and LSB-first, full-duplex with distinct patterns on `SDO` and `SDI`. |
| `txapi` | `Transfer`, write-only `Tx(w, nil)`, read-only `Tx(nil, r)`, and `CS` framing. |
| `setbaud` | `SetBaudRate` on an enabled bus followed by `GetBaudRate` and a transfer. |
| `rates` | Steps up from 250 kHz to 2 MHz and reports the highest rate the 16 MHz AVR peer keeps up with. |
| `sckfreq` | Measures the SCK frequency at 100 kHz, 50 kHz and the 11.7 kHz minimum. It must match `GetBaudRate` within 5% and be no more than 3% above the request. A driver may reject 50 kHz or 11.7 kHz as below its minimum, and the check is then skipped. |

## Failure modes

| Failure | Likely cause |
| --- | --- |
| `FAIL ping` | Control UART wiring (`D0`/`D1` not crossed or no common ground), or peer not flashed. |
| `mode*-msb` or `mode*-lsb` fails | Wrong `CPOL`, `CPHA`, or bit order (`LSBF`), or `SDO`/`SDI` swapped. |
| `transfer` or `tx-*` fails | Data register access width mismatch or missing `SPRF`/`SPTEF` wait. |
| `cs-frame` fails | `CS` pin (`D10`) not wired to peer `SS` (`D10`). |
| `setbaud-*` fails or hangs | Baud registers written while SPI is enabled or without waiting for idle. |
| `sck-*` fails | Bitrate divider formula or clock frequency assumption is wrong. |
| `sck-*` fails with `faster than requested` | The driver picked a divider that is too small. |
