//go:build tinygo && !arduino_uno_r4_wifi && !adafruit_esp32_feather_v2

package main

import "machine"

var link = machine.DefaultUART
