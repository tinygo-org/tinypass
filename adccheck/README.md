# ADC check

Hardware test for the TinyGo ADC driver and `ReadTemperature`. A peer board
sets voltages on the analog inputs of the device under test (DUT). The host
program talks to both boards over their USB serial ports and checks the
readings.

Two kinds of peer are supported.

| Peer | Output | Range | Checks |
| --- | --- | --- | --- |
| XIAO SAMD21 | 10-bit DAC | 0 to 3.3 V | Readings as a ratio to the peer supply |
| Uno R3 or Nano R3 | 8-bit PWM through an RC filter | 0 to 5 V | Linearity, since the peer supply is not known |

## Setup

1. Connect `GND` to `GND` first. Do not connect `5V` or `3V3` between boards.
2. Wire the peer to the DUT.

   XIAO SAMD21 peer:

   | Signal | XIAO SAMD21 | DUT (UNO R4 / Nano R4) |
   | --- | --- | --- |
   | Reference | `D1` | `A1` |
   | Signal | `A0` (DAC) | `A2` |

   Uno R3 or Nano R3 peer, with a 10 kΩ resistor and a 1 µF capacitor:

   | Signal | Uno R3 / Nano R3 | DUT (UNO R4 / Nano R4) |
   | --- | --- | --- |
   | Reference | `D2` through 10 kΩ | `A1` |
   | Signal | `D3` through 10 kΩ, 1 µF from the DUT side to `GND` | `A2` |

   The R3 5 V rail can be above the DUT AVCC0, so keep the series resistors.
   For a different filter, pass its time constant with `-rc-tau`.

3. Flash both boards.

   ```
   tinygo flash -target xiao ./adccheck/peer
   # or
   tinygo flash -target arduino -port <peer-port> ./adccheck/peer

   tinygo flash -target arduino-uno-r4-wifi -port <dut-port> ./adccheck/dut
   ```

4. Run the host program.

   ```
   go run ./adccheck -port <dut-port> -peer-port <peer-port> [-rc-tau 10ms]
   ```

## Output

| Line | Meaning |
| --- | --- |
| `RUN <group>` | A test group started. |
| `END <group> <n>ms` | The group finished. |
| `PASS <name> <detail>` | One check passed. |
| `FAIL <name> <detail>` | One check failed. |
| `SKIP <name> <detail>` | The DUT cannot run this check. |
| `# ...` | Notes. Not a result. |
| `DONE` | All tests finished. |

The program exits 0 if no check failed, 1 if any failed, and 2 on an error.

## What the tests verify

| Group | Checks |
| --- | --- |
| `levels` | Both inputs read near 0 when driven low. The reference reads high. Full scale output reads the reference (DAC) or near full scale (PWM). |
| `ramp` | 11 levels from 0 to full scale are monotonic. DAC: each is within 1% of the expected ratio. PWM: each unsaturated level is within 1% of a line through 20% and 70%, and the gain is plausible. |
| `configs` | 12-bit, 16 added samples, averaging, and sampling times of 1 µs and 5 µs read the same voltage within 0.3%. |
| `noise` | Standard deviation of 256 reads of the high impedance input is below 0.05% of full scale. The peer inputs are only reported, since they carry the peer supply noise. |
| `settle` | The high impedance input (the AVCC divider on the R4 boards) reads the same after a read at either rail. Catches a too short default sampling time. |
| `temperature` | `ReadTemperature` is between 0 and 70 °C and within 3 °C over 1 second. |

## Protocol

Both boards read one command per line at 115200 baud and reply with one line.
Any command can reply `ERR <reason>`.

DUT:

| Command | Reply |
| --- | --- |
| `P` | `PONG` |
| `I` | `DUT <hiz>`, where `hiz` is 1 if channel 2 exists |
| `C res samples sampleUs` | `OK`. Configures all channels, 0 means the driver default. |
| `M ch n` | `V n sum min max sumsq` for n reads of channel ch |
| `X a b n` | `V ...` for n reads of channel b, each right after a read of channel a |
| `T` | `T <milli-celsius>` |

Channel 0 is the reference input, 1 the signal input and 2 the high impedance input.

Peer:

| Command | Reply |
| --- | --- |
| `P` | `PONG` |
| `I` | `PEER <dac\|pwm> <max> <supply-mV>` |
| `S level` | `OK`. Sets the output, 0 to max. |
| `R 0\|1` | `OK`. Drives the reference pin low or high. |
