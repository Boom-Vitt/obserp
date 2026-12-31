package bundle

import "golang.org/x/sys/unix"

// Explicit stop and the serving CLI can observe ERP exit together. Serialize
// authenticated pg_ctl calls on this cluster's inode, including ownership checks.
func lockPostgresStop(data string) (func(), error) {
	fd, err := unix.Open(data, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	for {
		err = unix.Flock(fd, unix.LOCK_EX)
		if err != unix.EINTR {
			break
		}
	}
	if err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	return func() { _ = unix.Close(fd) }, nil
}
