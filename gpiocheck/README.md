# GPIO interrupt check

Hardware test for `Pin.SetInterrupt` on any board. Two boards are wired
together. The device under test (DUT) runs `dut/` and a peer (ATmega328P Uno R3
/ Nano R3 for 5 V DUTs, or RP2040 Raspberry Pi Pico for 3.3 V DUTs) runs
`peer/`. The DUT reports results to a host PC over its USB serial port.

## Setup

1. Connect `GND` to `GND` first. Do not connect `5V` or `3V3` between boards.
2. Wire the control UART and GPIO signals between the DUT and the peer:

   | Signal | DUT (UNO R4 / Nano R4) | Peer (Uno R3 / Nano R3, 5 V) | Peer (Pico RP2040, 3.3 V) |
   | --- | --- | --- | --- |
   | Control UART | `D1` TX, `D0` RX | `D0` RX, `D1` TX | `GP1` RX, `GP0` TX |
   | Edge input 1 | `D2` | `D7` | `GP3` |
   | Response | `D4` | `D2` | `GP6` |
   | Edge input 2 | `D3` | `D6` | `GP4` |

   3.3 V DUTs for the Pico peer:

   | Signal | Pico or Pico 2 DUT | Feather ESP32 V2 DUT | XIAO SAMD21 DUT | Pico peer |
   | --- | --- | --- | --- | --- |
   | Control UART | `GP0` TX, `GP1` RX | `TX`, `RX` (`UART2`) | `D6` TX, `D7` RX | `GP1` RX, `GP0` TX |
   | Edge input 1 | `GP3` | `A0` | `D0` | `GP3` |
   | Response | `GP6` | `27` | `D2` | `GP6` |
   | Edge input 2 | `GP4` | `A1` | `D1` | `GP4` |

   Check that both boards use the same logic level or add a level shifter.
3. Flash each board. Disconnect `D0`/`D1` while flashing an Uno R3 or Nano R3
   peer because its USB bridge shares those pins.

   ```
   tinygo flash -target arduino -port <peer-port> ./gpiocheck/peer
   # or for a 3.3 V DUT using a Pico peer:
   tinygo flash -target pico ./gpiocheck/peer

   tinygo flash -target arduino-uno-r4-wifi -port <dut-port> ./gpiocheck/dut
   ```

4. Run the host program:

   ```
   go run ./gpiocheck -port <dut-usb-port> [-timeout 2m]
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
| `SKIP <name> <detail>` | The board or driver does not support this check. |
| `# ...` | Notes or progress. Not a result. |
| `DONE` | All tests finished. |

The program exits 0 if no test failed, 1 if any failed, and 2 on timeout.

## Peer protocol

The peer runs a command server on its UART at 115200 baud. Multi-byte values
are little endian. Timing uses 16 MHz ticks (62.5 ns per tick).
Commands arrive as frames, see
[Peer commands](../README.md#peer-commands).

| Command | Action |
| --- | --- |
| `P` | Reply `K`. |
| `S` mask8 level8 | Drive selected outputs (`bit0`=out1, `bit1`=out2) to `level`. Reply `S`. |
| `G` mask8 count16 high16 low16 txEvery16 | Drive `count` high/low pulses of `high` and `low` ticks on selected outputs. If `txEvery > 0`, send `'x'` on UART every `txEvery` pulses. Reply `G`. |
| `L` timeoutMs16 | Drive out1 rising edge and time 16 MHz ticks until response input goes high. Reply `'L'`, `ticks32`, `ok8`. |
| `A` | Clear the falling edge latch of the response input. Reply `A`. |
| `Q` | Reply `'Q'`, `fell8`, `high8`. `fell8` is 1 if the response input fell since `A`. |

## What the tests verify

| Group | Checks |
| --- | --- |
| `ping` | Control UART wiring and peer response. |
| `edges` | 1000 pulses for `PinRising`, `PinFalling`, and `PinToggle` (expect 1000, 1000, 2000) with callback `Pin` and `pin.Get()` matching each edge. |
| `disable` | `SetInterrupt(0, nil)` suppresses all callbacks. |
| `reconfig` | Calling `SetInterrupt` again on the same pin replaces the trigger mode. |
| `dual` | Concurrent interrupts on input 1 and input 2 count independently. |
| `conflict` | A second pin sharing an interrupt channel returns `ErrNoPinChangeChannel`. After unsetting the second pin, the owner still counts 10 of 10 pulses. Handoff to the second pin succeeds after release. |
| `latency` | Edge to callback response time on the response pin over 20 trials. |
| `shortpulse` | Shrink pulse width from 100 us down to 62.5 ns and report shortest reliable width. Widths are nominal. On the AVR peer, widths of 2 ticks or less give a 1 cycle pulse, and 4, 8 and 16 ticks give about 3, 7 and 15 cycles. |
| `load` | 1000 pulses while receiving UART bytes and printing over the console. |
| `configure` | `Configure` after `SetInterrupt` stops callbacks on RA4M1, the pin keeps its channel until `SetInterrupt(0, nil)`, and `SetInterrupt` re-arms it. |
| `uartreconf` | Reconfiguring the control UART leaves both pin interrupts linked. |
| `rate` | Shrinks the gap between 1 us pulses until edges are lost and reports the shortest period timed on the DUT. Passes at 50 us or less. The AVR peer cannot go below about 5.7 us. |
| `selfdisable` | A callback that calls `SetInterrupt(0, nil)` on its own pin fires once, and the pin can be armed again. |
| `glitch` | `Configure` does not pull a high pin low. `glitch-pulse` checks that the peer sees a short low pulse. `glitch-output` configures a high output as an output again. `glitch-hold` configures a pad that the RP2350 holds high with its ISO bit, as after a deep sleep. The AVR peer can miss a pulse shorter than 62.5 ns. |

On the RP2040 and the RP2350, `glitch-output` needs tinygo-org/tinygo#7677.
`glitch-hold` needs tinygo-org/tinygo#7665.

## Tested boards

Verified on Arduino UNO R4 WiFi with an Arduino Uno R3 peer, and on Seeed XIAO
SAMD21 with a Pico peer. The XIAO needs tinygo-org/tinygo#7503. The Pico, UNO R4
Minima and Nano R4 DUT pin files build but have not run on hardware. The Feather
ESP32 V2 pin file has not been built or run.
