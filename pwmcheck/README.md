# PWM check

Hardware test for the TinyGo PWM driver of any board. Two boards are wired
together. The device under test (DUT) runs `dut/` and a peer (ATmega328P Uno R3
/ Nano R3 for 5 V DUTs, or RP2040 Raspberry Pi Pico for 3.3 V DUTs) runs
`peer/`. The DUT reports results to a host PC over its USB serial port.

## Setup

1. Connect `GND` to `GND` first. Do not connect `5V` or `3V3` between boards.
2. Wire the control UART and PWM signals between the DUT and the peer:

   | Signal | DUT (UNO R4 / Nano R4) | Peer (Uno R3 / Nano R3, 5 V) | Peer (Pico RP2040, 3.3 V) |
   | --- | --- | --- | --- |
   | Control UART | `D1` TX, `D0` RX | `D0` RX, `D1` TX | `GP1` RX, `GP0` TX |
   | PWM output | `D3` (primary) or `D9` (secondary) | `D8` (Timer1 `ICP1`) | `GP2` |
   | `Set` marker | `D4` | `D2` | `GP6` |

   Feather ESP32 V2 DUT for the Pico peer:

   | Signal | Feather ESP32 V2 | Pico peer |
   | --- | --- | --- |
   | Control UART | `TX`, `RX` (`UART2`) | `GP1` RX, `GP0` TX |
   | PWM output | `A0` (`PWM0`, primary) or `A1` (`PWM1`, secondary) | `GP2` |
   | `Set` marker | `27` | `GP6` |

   Check that both boards use the same logic level or add a level shifter.
3. Flash each board. Disconnect `D0`/`D1` while flashing an Uno R3 or Nano R3
   peer because its USB bridge shares those pins.

   ```
   tinygo flash -target arduino -port <peer-port> ./pwmcheck/peer
   # or for a 3.3 V DUT using a Pico peer:
   tinygo flash -target pico ./pwmcheck/peer

   tinygo flash -target arduino-uno-r4-wifi -port <dut-port> ./pwmcheck/dut
   ```

4. Run the host program:

   ```
   go run ./pwmcheck -port <dut-usb-port> [-timeout 2m] [-secondary]
   ```

   Pass `-secondary` after moving the PWM jumper to the secondary pin (`D9`) to
   test a 16-bit timer.

## Output

The DUT prints these lines. The host program shows them as they arrive.

| Line | Meaning |
| --- | --- |
| `READY` | Waiting for a command from the host. Printed every second. |
| `RUN <group>` | A test group started. |
| `END <group> <n>ms` | The group finished. |
| `PASS <name> <detail>` | One check passed. |
| `FAIL <name> <detail>` | One check failed. |
| `SKIP <name> <detail>` | The driver does not support this check. |
| `# ...` | Notes or progress. Not a result. |
| `DONE` | All tests finished. |

The program exits 0 if no test failed, 1 if any failed, and 2 on timeout.

## Peer protocol

The peer runs a command server on its UART at 115200 baud. Values are little
endian. Timer1 runs at 16 MHz (62.5 ns per tick).
Commands arrive as frames, see
[Peer commands](../README.md#peer-commands).

| Command | Action |
| --- | --- |
| `P` | Reply `K`. |
| `M` windowMs16 | Measure `D8` for `windowMs` ms. Reply `'M'`, `edges32`, `period32`, `high32`, `minPeriod32`, `maxPeriod32`, `level8`. |
| `L` targetHigh32 timeoutMs16 | Wait for `D2` high, then count PWM periods until high time matches `targetHigh32`. Reply `'L'`, `periods16`, `high32`, `ok8`. |

## What the tests verify

| Group | Checks |
| --- | --- |
| `ping` | Control UART wiring and peer response. |
| `duty` | 25%, 50%, and 75% duty at 1 kHz match within tolerance. |
| `extremes` | 0% duty is flat low and 100% duty is flat high (zero edges for 150 ms). |
| `inverting` | `SetInverting(ch, true)` flips 25% to 75% high and swaps 0% and 100% levels. |
| `freqs` | 50 Hz, 1 kHz, and 100 kHz at 50% duty. |
| `setperiod` | `SetPeriod` from 1 kHz to 2 kHz preserves 50% duty and reports min/max cycle period across the switch. |
| `latency` | Number of PWM periods between `Set` and the new duty appearing on the pin. |

## Failure modes

| Failure | Likely cause |
| --- | --- |
| `FAIL ping` | Control UART wiring (`D0`/`D1` not crossed or no common ground), or peer not flashed. |
| `duty-0` or `duty-100` has `edges>0` | Driver emits a 1-tick runt pulse at 0% or 100% duty instead of a flat level. |
| `inv-*` fails | `SetInverting` does not invert compare output or 0%/100% forced levels. |
| `freq-50hz` or `freq-100khz` fails | Prescaler selection or top calculation is off at low or high frequency. |
| `setperiod` fails | `SetPeriod` did not rescale the compare value or glitched the timer. |
| `latency` fails | Marker pin `D4`->`D2` not wired, or `Set` did not update the buffered compare register. |
