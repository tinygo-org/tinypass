//go:build tinygo && !arduino_uno_r4_wifi && !adafruit_esp32_feather_v2

package main

import "machine"

// The UART that connects to the peer. Add a file like link_<board>.go with
// the board build tag for boards where machine.DefaultUART is the console.
var link = machine.DefaultUART
