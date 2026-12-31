//go:build !darwin

package bundle

func lockPostgresStop(string) (func(), error) { return func() {}, nil }
