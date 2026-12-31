//go:build !linux

package main

import "net"

func inheritedDaemonListener() (net.Listener, error) { return nil, nil }
