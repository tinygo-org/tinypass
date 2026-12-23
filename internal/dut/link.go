//go:build tinygo && !arduino_uno_r4_wifi && !adafruit_esp32_feather_v2

package dut

import "machine"

var Link = machine.DefaultUART
