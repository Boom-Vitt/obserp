//go:build desktop && !darwin

package main

func claimGUIInstance() (bool, error) { return true, nil }

func setReconnectTarget(string) {}
