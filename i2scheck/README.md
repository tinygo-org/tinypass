# I2S check

Hardware test for the TinyGo I2S driver of any board. Two boards are wired
together. The device under test (DUT) runs `dut/` and an RP2040 Raspberry Pi
Pico peer runs `peer/`, using PIO0 to capture or drive SCK, WS, SD, and MCK.
The DUT reports results to a host PC over its USB serial port.

## Setup

1. Connect `GND` to `GND` first. Do not connect `3V3` or `5V` between boards.
2. Wire the control UART and I2S bus between the DUT and the Pico peer:

   | Signal | XIAO BLE / ESP32-C3 / ESP32-S3 | XIAO SAMD21 | Feather M0 | Peer (Pico RP2040, 3.3 V) |
   | --- | --- | --- | --- | --- |
   | Control UART | `D6` TX, `D7` RX | `D6` TX, `D7` RX | `D10` TX, `D11` RX | `GP1` RX, `GP0` TX |
   | I2S `SCK` | `D2` | `D2` (`PA10`) | `D1` (`PA10`) | `GP2` |
   | I2S `WS` | `D3` | `D3` (`PA11`) | `D0` (`PA11`) | `GP3` |
   | I2S `SD` | `D4` | `D4` (`PA08`) | `D4` (`PA08`) | `GP4` |
   | I2S `SDI` (optional `-duplex`) | `D5` | none | none | `GP5` |
   | I2S `MCK` (optional `-mclk`) | none | `D5` (`PA09`) | `D3` (`PA09`) | `GP6` |

   Check that both boards use 3.3 V logic or add a level shifter. No pull-up
   resistors are needed.

   The SAMD21 pins come from the SAMD21 datasheet I/O multiplexing table
   (section 7), function G: `PA07` SD0, `PA08` SD1, `PA09` MCK0, `PA10` SCK0,
   `PA11` FS0. The Seeed XIAO core defines no I2S pins.

   The SAMD21 driver supports neither `I2SModeSourceReceiver` nor
   `MainClockOutput` (tinygo-org/tinygo#7176), so `duplex` and `mclk` are
   skipped there. The ESP32 and nRF52 drivers do not support `MainClockOutput`,
   so `mclk` is skipped there too.
3. Flash each board:

   ```
   tinygo flash -target pico ./i2scheck/peer
   tinygo flash -target xiao -port <dut-port> ./i2scheck/dut
   ```

   Other DUT targets are `feather-m0`, `xiao-ble`, `xiao-esp32c3`, and
   `xiao-esp32s3`.

4. Run the host program:

   ```
   go run ./i2scheck -port <dut-usb-port> [-timeout 2m] [-duplex] [-mclk]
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
| `SKIP <name> <detail>` | The driver or board does not support this check. |
| `# ...` | Notes or progress. Not a result. |
| `DONE` | All tests finished. |

The program exits 0 if no test failed, 1 if any failed, and 2 on timeout.
`SKIP` lines do not count as failures. Lines from a run that was already going
when the host program started are shown but not counted.

## Peer protocol

Flash the peer and the DUT from the same revision. The reply formats change
between revisions, and a mismatch shows up as peer reply timeouts.

The peer runs a command server on UART0 (`GP0`/`GP1`) at 115200 baud. Values
are little endian.
Commands arrive as frames, see
[Peer commands](../README.md#peer-commands).

| Command | Action |
| --- | --- |
| `P` | Reply `K`. |
| `M` windowMs16 | Reply `K`, measure SCK/WS edges and slot widths over `windowMs`, reply `'M'`, `sckEdges32`, `wsEdges32`, `elapsedUS32`, `minSlot16`, `maxSlot16`, `maxWsGapUS32`. |
| `C` maxFrames16 dataBits8 std8 timeoutMs16 | Reply `K`, capture target frames (`std`: 0=Philips, 1=MSB, 2=LSB), reply `'C'`, `got16`, `nonZero16`, 4 `[left32, right32]` frames, `minSlot16`, `maxSlot16`, `maxWsGapUS32`. |
| `S` frames16 baseL16 baseR16 timeoutMs16 | Reply `K`, verify continuous incrementing 16-bit Philips stream, reply `'S'`, `got16`, `matched16`, `drops16`, `repeats16`, `maxWsGapUS32`, `split16`. `drops` counts skipped sequence values plus silent or corrupt frames. `split` counts non-silent frames whose left and right samples disagree. |
| `T` rateHz32 frames16 baseL16 baseR16 pinSel8 | Reply `K`, drive SCK/WS/SD as 16-bit Philips controller (`pinSel` 0=`GP4`, 1=`GP5`), reply `'T'`, `sent16`. |
| `E` rateHz32 maxFrames16 timeoutMs16 | Reply `K`, drive SCK/WS as controller while capturing `GP4`, reply `'E'` with capture payload. |
| `L` enable8 | Enable or disable PIO hardware loopback `GP4 -> GP5`. Reply `K`. |
| `K` windowMs16 | Reply `K`, count MCK rising edges on `GP6`, reply `'K'`, `edges32`, `elapsedUS32`. |

## What the tests verify

| Group | Checks |
| --- | --- |
| `ping` | Control UART wiring and peer response. |
| `clock` | SCK and WS toggle after `Configure` with default settings, and `WriteStereo` returns before a timeout. |
| `rate` | Measured WS rate matches `AudioFrequency` (16, 44.1, 48 kHz) and SCK rate matches `WS * 32`. |
| `data` | Left and right 16-bit patterns from `WriteStereo`. |
| `mono` | `WriteMono` with `Stereo` false (16-bit) and 32-bit mono data. |
| `order` | Left and right words stay on the same WS phase across repeated `Configure`, `Enable(true)`, write, `Enable(false)` cycles (tinygo-org/tinygo#7176 review). |
| `monoseq` | `WriteMono` of consecutive samples puts each sample on both slots of one frame with no skipped samples, also after a TX underrun between writes. |
| `receive` | Peer acts as controller and drives SD; checks `ReadStereo` and `ReadMono` in `I2SModeReceiver`. |
| `extclock` | `I2SClockSourceExternal`, with the peer generating SCK and WS for both TX and RX. |
| `standard` | Philips, MSB, and LSB bit alignment relative to the WS edge. With 16-bit data in 16-bit slots MSB and LSB give the same bits, so only Philips vs non-Philips is checked. |
| `format` | 8, 16, 24, and 32-bit `DataFormat`, including slot width. Formats the driver rejects are skipped. |
| `stream` | Back-to-back `WriteStereo` calls with no WS gaps, drops, or repeats. |
| `retune` | `SetSampleFrequency` while running, and `Enable(false)` followed by `Enable(true)`. |
| `errors` | `SetSampleFrequency(0)` returns `ErrInvalidSampleFrequency` and `WriteStereo` returns `n == len(b)`. |
| `duplex` | Optional (`-duplex`). `I2SModeSourceReceiver` with peer looping `GP4` back to `GP5`. Skipped on boards without a separate SDI pin or when the driver does not support it. |
| `mclk` | Optional (`-mclk`). `MainClockOutput` frequency on `GP6` matches an expected multiple of `AudioFrequency`. Skipped when the driver does not support `MainClockOutput`. |
