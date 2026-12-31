//go:build desktop && !darwin

package main

// Native reminder notifications are macOS-only for now; other desktops keep the in-app toast.
func installNotifications() {}
