package bundle

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Secrets live beside (not inside) PGDATA so initdb can use an empty directory.
// They are part of the backup/recovery set, never process arguments or logs.
type dbCredentials struct{ admin, auth, rest string }

var databaseCredentials = struct {
	sync.RWMutex
	values map[string]dbCredentials
}{values: make(map[string]dbCredentials)}

func secretsDir(data string) string   { return data + ".secrets" }
func passwordPath(data string) string { return filepath.Join(secretsDir(data), "admin.password") }

func privateDirectory(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		if err = os.MkdirAll(path, 0o700); err != nil {
			return err
		}
		if err = hardenCreated(path); err != nil {
			return err
		}
		info, err = os.Lstat(path)
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !currentOwner(path, info) || !privateMode(info) {
		return errors.New("native data requires a private current-user-owned directory (0700/private ACL); refusing to change unrelated permissions")
	}
	return nil
}
func privateRead(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !currentOwner(path, info) || !privateMode(info) {
		return nil, errors.New("database credential must be a private current-user-owned regular file")
	}
	f, err := openPrivateFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil || !os.SameFile(info, after) || after.Size() > 1024 {
		return nil, errors.New("database credential changed or is invalid")
	}
	body := make([]byte, after.Size())
	_, err = f.ReadAt(body, 0)
	return body, err
}

// LoadOrCreatePrivateKey loads or creates a fixed-length secret file inside the
// private owner-only secrets directory, safely migrating any valid legacy
// <dir>/<name> file while preserving the original and failing closed on
// symlinks, permissive ACLs, or contradictory key material.
func LoadOrCreatePrivateKey(dir, name string, size int) ([]byte, error) {
	cleanDir := filepath.Clean(strings.TrimSpace(dir))
	if strings.TrimSpace(dir) == "" || cleanDir == "." || name == "" || name == "." || name == ".." || filepath.Base(name) != name || size <= 0 || size > 1024 {
		return nil, errors.New("invalid private key request")
	}

	legacyPath := filepath.Join(cleanDir, name)
	var legacyBytes []byte
	legacyExists := false
	if _, lErr := os.Lstat(legacyPath); lErr == nil {
		legacyExists = true
		body, rErr := privateRead(legacyPath)
		if rErr != nil {
			return nil, rErr
		}
		if len(body) != size {
			return nil, errors.New("invalid legacy private key length")
		}
		legacyBytes = body
	} else if !os.IsNotExist(lErr) {
		return nil, lErr
	}

	secDir := secretsDir(cleanDir)
	if err := privateDirectory(secDir); err != nil {
		return nil, err
	}
	path := filepath.Join(secDir, name)
	body, err := privateRead(path)
	if err == nil {
		if len(body) != size {
			return nil, errors.New("invalid private key length")
		}
		if legacyExists && subtle.ConstantTimeCompare(body, legacyBytes) != 1 {
			return nil, errors.New("contradictory legacy and secrets key files")
		}
		return body, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}

	var key []byte
	if legacyExists {
		key = append([]byte(nil), legacyBytes...)
	} else {
		key = make([]byte, size)
		if _, rErr := rand.Read(key); rErr != nil {
			return nil, rErr
		}
	}

	f, oErr := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if oErr != nil {
		if os.IsExist(oErr) {
			body, rErr := privateRead(path)
			if rErr != nil {
				return nil, rErr
			}
			if len(body) != size {
				return nil, errors.New("invalid private key length")
			}
			if legacyExists && subtle.ConstantTimeCompare(body, legacyBytes) != 1 {
				return nil, errors.New("contradictory legacy and secrets key files")
			}
			return body, nil
		}
		return nil, oErr
	}
	cleanup := func(e error) ([]byte, error) {
		_ = f.Close()
		_ = os.Remove(path)
		return nil, e
	}
	if hErr := hardenCreated(path); hErr != nil {
		return cleanup(hErr)
	}
	n, wErr := f.Write(key)
	if wErr == nil && n != size {
		wErr = errors.New("short private key write")
	}
	if wErr != nil {
		return cleanup(wErr)
	}
	if sErr := f.Sync(); sErr != nil {
		return cleanup(sErr)
	}
	if cErr := f.Close(); cErr != nil {
		_ = os.Remove(path)
		return nil, cErr
	}
	return key, nil
}

func loadDBCredentials(data string, create bool) (dbCredentials, error) {
	var result dbCredentials
	if err := privateDirectory(secretsDir(data)); err != nil {
		return result, err
	}
	for _, item := range []struct {
		name string
		dest *string
	}{{"admin.password", &result.admin}, {"auth.password", &result.auth}, {"rest.password", &result.rest}} {
		path := filepath.Join(secretsDir(data), item.name)
		body, err := privateRead(path)
		if os.IsNotExist(err) && create {
			bytes := make([]byte, 32)
			if _, err = rand.Read(bytes); err != nil {
				return result, err
			}
			value := hex.EncodeToString(bytes)
			f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if e != nil {
				return result, e
			}
			if e = hardenCreated(path); e != nil {
				_ = f.Close()
				return result, e
			}
			_, e = f.WriteString(value + "\n")
			if e == nil {
				e = f.Sync()
			}
			closeErr := f.Close()
			if e != nil {
				return result, e
			}
			if closeErr != nil {
				return result, closeErr
			}
			body = []byte(value)
		} else if err != nil {
			return result, errors.New("private database credentials are unavailable; use the documented secure-db migration for an owned legacy cluster")
		}
		value := strings.TrimSpace(string(body))
		if len(value) != 64 {
			return result, errors.New("invalid private database credential")
		}
		if _, err := hex.DecodeString(value); err != nil {
			return result, errors.New("invalid private database credential")
		}
		*item.dest = value
	}
	return result, nil
}
func rememberCredentials(addr string, credentials dbCredentials) {
	databaseCredentials.Lock()
	databaseCredentials.values[addr] = credentials
	databaseCredentials.Unlock()
}
func passwordFor(addr, user string) string {
	databaseCredentials.RLock()
	credentials := databaseCredentials.values[addr]
	databaseCredentials.RUnlock()
	switch user {
	case "boombignose":
		return credentials.admin
	case "boombignose_auth":
		return credentials.auth
	case "boombignose_rest":
		return credentials.rest
	}
	return ""
}

func secureClusterMarker(data string) string { return filepath.Join(secretsDir(data), "cluster.path") }
func markSecureCluster(data string) error {
	return writeDataFile(secretsDir(data), "cluster.path", []byte(filepath.Clean(data)+"\n"))
}
func isSecureCluster(data string) bool {
	value, err := privateRead(secureClusterMarker(data))
	return err == nil && strings.TrimSpace(string(value)) == filepath.Clean(data)
}
