//go:build !darwin

package main

import "io"

var mlxChatLockPath = ""

// Direct MLX runs only on macOS.
func lockMachineChat(string) (io.Closer, error) { return io.NopCloser(nil), nil }
