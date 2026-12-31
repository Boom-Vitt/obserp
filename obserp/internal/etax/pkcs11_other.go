//go:build !linux || android || (!amd64 && !arm64)

package etax

func openP11Driver(string) (*p11Driver, error) { return nil, ErrTokenUnavailable }
