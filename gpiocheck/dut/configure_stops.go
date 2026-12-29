//go:build tinygo && (ra4m1 || atsamd21)

package main

// Configure clears the pin mux bit that routes the pin to the interrupt
// controller (RA4M1 PFS ISEL, SAMD21 PINCFG PMUXEN).
const configureStopsIRQ = true
