//go:build tinygo && !scheduler.cores

package main

func pinReader() {}

func pinWriter(id int) {}

func currentCore() int { return 0 }
