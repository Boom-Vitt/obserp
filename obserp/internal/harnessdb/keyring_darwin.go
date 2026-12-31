//go:build darwin

package harnessdb

func osProtectKey(plain []byte) ([]byte, error) {
	return append([]byte(nil), plain...), nil
}

func osUnprotectKey(sealed []byte) ([]byte, error) {
	return append([]byte(nil), sealed...), nil
}
