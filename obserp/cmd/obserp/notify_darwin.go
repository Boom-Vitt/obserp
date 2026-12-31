//go:build desktop && darwin

package main

/*
#cgo LDFLAGS: -framework AppKit -framework Foundation -framework WebKit -framework UserNotifications
void obserpInstallNotificationsAsync(void);
*/
import "C"

// installNotifications lets the local ERP page post native reminder notifications. See notify_darwin.m.
func installNotifications() { C.obserpInstallNotificationsAsync() }
