//go:build !linux && !darwin

package main

import "github.com/Boom-Vitt/obserp/internal/modules/finance"

func initializeETax(string) (string, error)                            { return "", errETaxProvision }
func enableETaxSigning(string, *finance.Handler) (func() error, error) { return nil, errETaxProvision }
