//go:build !darwin || ios || mobileembed || !cgo

package main

func hostUsage() map[string]int { return map[string]int{} }
