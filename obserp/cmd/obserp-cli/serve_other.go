//go:build !darwin

package main

import (
	"context"
	"errors"
)

func superviseServe(context.Context, string) error {
	return errors.New("supervised serve is only available on macOS")
}
