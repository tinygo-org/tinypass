//go:build tinygo && !scheduler.cores

package main

func pinReader() {}

func currentCore() int { return 0 }
