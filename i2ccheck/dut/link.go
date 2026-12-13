//go:build tinygo && !arduino_uno_r4_wifi

package main

import "machine"

var link = machine.DefaultUART
