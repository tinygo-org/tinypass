# USB stall test

Checks that a board keeps running, and sends and receives clean data, when
the USB host misbehaves. The host stops reading, closes the port, toggles DTR,
changes the line coding or floods the board with data. A program that prints
to a closed or unread port must not stay blocked once the host is gone.

Two boards are used. The device under test (DUT) runs `flood/`, which prints
without end over USB. It also sends one byte over its UART every 256 lines.
The peer runs `monitor/`, which sends every byte it receives back out of its
UART. The peer must have a USB bridge on that UART, such as an Arduino Uno R3.
A board without a bridge can send the bytes to its USB console instead, as the
Arduino Nano R4 does in `monitor/link_arduino_nano_r4.go`. The host reads the
peer port to see whether the DUT main loop still runs.

`flood/` and `monitor/` use `machine.DefaultUART` for the link. On a board
where that is not wired to the header, such as the Arduino Uno R4 WiFi, add a
`link_<board>.go` with the board build tag to each of them. If that UART
has no default pins on the header, `flood/` also sets them in `linkPins`, as
`flood/link_adafruit_esp32_feather_v2.go` does.

## Setup

1. Connect DUT TX to peer RX and DUT ground to peer ground. Only this
   direction is needed. Do not connect peer TX to a 3.3 V DUT.
2. Flash the peer. The DUT drives the shared RX line of the peer, so the peer
   bootloader fails to sync while the DUT runs. Flash the peer while the DUT
   is in its bootloader or with the DUT TX wire unplugged.

   ```
   tinygo flash -target arduino -port <peer-port> ./usbstall/monitor
   ```

3. Flash the DUT with a USB console.

   ```
   tinygo flash -target <dut-target> -port <dut-port> ./usbstall/flood
   ```

   On a multicore board such as the RP2040 or RP2350, also build it with
   `-scheduler=cores`. The main loop then runs on core 1 while the USB
   interrupt stays on core 0, so every receive handoff crosses cores. Run
   `stream` and `writers` in both builds.

   ```
   tinygo flash -target pico -scheduler=cores -port <dut-port> ./usbstall/flood
   ```

4. Run the host program.

   ```
   go run ./usbstall -dut <dut-port> -peer <peer-port> [-stall 60s] [-scenario all]
   ```

Opening the peer port resets an Arduino, so the program waits two seconds
after it opens.

## Scenarios

Some scenarios stop reading the DUT port for `-stall`. The DUT sends until the
host buffer is full and then blocks in `println`. The program prints `#` lines
that show the main loop state every 10 seconds. If the loop never stops, use a
longer `-stall`. Boards that send slowly need more time. Select one scenario
with `-scenario <name>`. The default `all` runs them in the order below.
Run the scenarios one at a time on a board you have not tested before. A
board that hangs needs a reset, and a hang stops every scenario after it.

`boundary` and `echo` send a length and then that many bytes. If the device
drops some of them, it waits for the rest and swallows the commands that
follow, so every later scenario reports `no answer from the device`. `bridge`
gives up after 2 seconds without data and does not have this problem. On a
board that may drop USB data, run `bridge` first, then `rxflood` and
`writers`, then `boundary` and `echo`, or reset the device between
scenarios. Run `stream` at the end. If it finds a stall the device stops
reading USB until it is reset.

```
for s in bridge rxflood writers boundary echo stream; do
	go run ./usbstall -dut <dut-port> -peer <peer-port> -scenario $s
done
```

| Scenario | Checks |
| --- | --- |
| `resume` | After the stall the host reads again. Data flows and the main loop runs. |
| `close` | After the stall the host closes the port. The main loop must run again without a host (`close-releases`). After a reopen data flows and the loop runs. |
| `flush` | Like `close`, with the DUT calling `Flush` in its loop. `Flush` must not wait for a host that is gone. |
| `cycle` | Open and close the port `-cycles` times, then toggle DTR `2*cycles` times, while the DUT floods. The DUT must keep running and the lines it sends must be intact and in order. |
| `control` | Change the baud rate and DTR `3*cycles` times while the DUT floods. The DUT must keep running and send clean lines. It never uses 1200 baud. |
| `rxflood` | Send 2 MiB to the DUT while it does not read. The write must finish, the DUT must answer afterwards and its main loop must run. It may drop data. |
| `boundary` | Transfer sizes around the USB packet size in both directions. The DUT sends 100 blocks of 1 to 255 bytes and the host checks every byte. The host sends 64 KiB in writes of 1 to 1024 bytes and the DUT reports the count and the sum. |
| `echo` | Send 256 KiB in writes of random sizes while reading the echo at the same time. The echo must match. |
| `stream` | Send a checked byte sequence for `-streamfor` (default 1 minute) in writes of 1 to 4096 bytes. The DUT drains it with a `Buffered` and `ReadByte` loop at a varying pace, so its receive buffer fills and empties many times. The DUT must keep reading and every byte must arrive in order. With `-scheduler=cores` this stresses the handoff between the USB interrupt on core 0 and the reader on core 1. The detail shows the rate, which compares the two schedulers. |
| `bridge` | Send 32 KiB in writes of 64, 1024 and 16384 bytes, as esptool does. The DUT copies each byte to its UART and the host reads it back from the peer port. Every byte must arrive in order. The host writes faster than the UART sends, so the DUT must make the host wait instead of dropping data. |
| `writers` | Three goroutines on the DUT write at once. Every byte must arrive. Lines may interleave. Build `flood` with `-scheduler=cores` on a multicore board to put the writers on both cores. |
| `throughput` | Measure bytes per second from the DUT. It fails only below `-minrate`. |
| `touch` | After the stall the host opens the port at 1200 baud and closes it. The DUT serial port must disappear, which means it entered its bootloader. This leaves the DUT in its bootloader. |

## Failure modes

| Failure | Meaning |
| --- | --- |
| `resume-data` | The USB transmit path does not restart after a stall. |
| `close-releases` | A write waiting for buffer space does not notice that DTR dropped. The program stays blocked until a host opens the port again. |
| `flush-releases` | `Flush` waits for a transfer that never completes after the host left. |
| `reopen-data` or `reopen-running` | The USB state is stuck after a close and reopen. |
| `cycle-*-data` with `bad>0` | Bytes were lost or reordered inside a line after a reopen or DTR change. |
| `cycle-*-running` or `control-running` | The main loop stopped after the host toggled the control lines. The USB transmit state is stuck. |
| The program stops printing during `cycle` or `control` | The device stopped answering control requests, so a call to open, close or set DTR on the host never returns. Reset the board. |
| `rxflood-write-completes` | The device never drains its receive buffer or never accepts data again, so the host write stays blocked. |
| `rxflood-answers` or `rxflood-running` | The receive path or the main loop is stuck after a receive overflow. |
| `boundary-tx-N` | The device loses or repeats bytes for blocks of N bytes. Check how the driver ends a transfer that is a multiple of the packet size. |
| `boundary-rx-N` | The device loses or changes bytes sent in writes of N bytes. |
| `echo-integrity` | Data was lost, repeated or changed while both directions were busy. The detail shows the first differing offset. |
| `bridge-N` with `got` below `want` | The device dropped bytes from the host when its receive buffer was full. The USB driver must NAK OUT packets until there is room. A USB to serial bridge built this way cannot flash a chip with esptool. |
| `bridge-N` with `got` equal to `want` but a difference | Bytes were changed or reordered between USB and the UART. |
| `stream-progress` | The DUT stopped receiving while the host was still sending. A packet the driver held when the buffer was full was never released, so `Buffered` stays 0 and the host is NAKed for good. Reset the DUT. A race between cores makes this more likely with `-scheduler=cores`. |
| `stream-data` | Bytes were lost, repeated or changed. `bad` counts positions that differ, so one lost packet makes every later byte count. |
| `writers-bytes` | Concurrent writers lose bytes. The transmit ring buffer needs locking. |
| `throughput` | The rate is below `-minrate`. |
| `touch-bootloader` | The 1200 baud touch is not handled while the main loop is blocked, or the board needs a different reset. Check how the board enters its bootloader. |
| All windows show the main loop stopped, even with the host reading | The peer does not see the DUT. Check the wire, the common ground and that the peer runs `monitor/`. |

## Arduino Uno R4 WiFi

The USB port of this board is an ESP32-S3 that bridges to a UART of the
RA4M1. The scenarios test that bridge and not the RA4M1 USB driver. The `close`,
`resume` and `flush` scenarios pass. `boundary-rx-N` fails for every N, and
`rxflood-write-completes`, `echo`, `writers` and `throughput` fail after it.

The host writes faster than the 115200 baud UART and nothing slows it down.
The bridge drops between a fifth and a quarter of the bytes before they reach
the UART. The UART driver counted no ring buffer overflow, no overrun and no
framing or parity error, so its 128 byte receive ring is not the cause. The
Arduino core fails `boundary-rx` on the same board in the same way. Skip these
scenarios on this board.

## Commands of the DUT firmware

`flood/` reads one byte commands from the host over USB. The other scenarios
use them to keep the DUT quiet while they check data. Lengths are 32 bit
little endian.

| Command | Action |
| --- | --- |
| `F` or `N` | Call `Flush` with every liveness byte, or stop doing that. |
| `Q` or `U` | Stop or resume the flood lines. |
| `P` | Print `pong`. |
| `Z` | Stop reading USB for 3 seconds. |
| `B` n | Write 100 blocks of n bytes. Byte k of block j is `byte(j+k)`. |
| `K` len | Swallow len bytes and print `sum <count> <sum>`. |
| `E` len | Echo the next len bytes. |
| `W` | Write lines from three goroutines and print `writers done`. |
| `S` | Print `stream ready core <n>`, then check the stream sequence until 2 seconds pass without data. Print `stream <count> <bad>` every 32 KiB and `streamed <count> <bad>` at the end. |
| `X` len | Print `forward ready`, copy the next len bytes to the UART, then print `forwarded <count>`. It stops after 2 seconds without data. |
