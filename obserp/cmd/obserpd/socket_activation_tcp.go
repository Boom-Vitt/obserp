//go:build linux || (darwin && !ios)

package main

import (
	"errors"
	"net"
	"os"
	"syscall"
)

func takeActivatedTCPListener(fd int) (net.Listener, error) {
	syscall.CloseOnExec(fd)
	file := os.NewFile(uintptr(fd), "systemd listener")
	defer file.Close() // net.FileListener creates its own descriptor.
	ln, err := net.FileListener(file)
	if err != nil {
		return nil, errors.New("obserpd: could not adopt activation fd")
	}
	if _, ok := ln.(*net.TCPListener); !ok {
		_ = ln.Close()
		return nil, errors.New("obserpd: activation fd must be a TCP listener")
	}
	return ln, nil
}
