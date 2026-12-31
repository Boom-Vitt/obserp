//go:build !darwin

package main

import "errors"

func swapUpdateContents(bool) error {
	return errors.New("application directory exchange requires macOS")
}
