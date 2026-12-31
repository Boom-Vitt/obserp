// Package harnessdb implements obserp's single-process encrypted local AI
// memory store powered by a pure-Go 4 KB Page-AEAD SQLite VFS (XChaCha20-Poly1305
// keyed via HKDF-SHA256) so zero plaintext bytes ever touch .sqlite or -wal files.
package harnessdb

import (
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"sync"

	"github.com/ncruces/go-sqlite3/util/vfsutil"
	"github.com/ncruces/go-sqlite3/vfs"
	"golang.org/x/crypto/chacha20poly1305"
)

const (
	logicalPageSize = 4096
	fileSaltSize    = 24
	headerMagic     = "OBSAEA01"
	headerPlainSize = 16 // 8-byte magic + uint64 logicalSize
	headerTotalSize = fileSaltSize + chacha20poly1305.NonceSizeX + headerPlainSize + 16
	physicalPageSz  = chacha20poly1305.NonceSizeX + logicalPageSize + 16
	aeadHKDFInfo    = "obserp-harnessdb-page-aead-v1"
)

var errCorruptOrWrongKey = errors.New("harnessdb: failed AEAD verification or invalid key")

type aeadVFS struct {
	base      vfs.VFS
	masterKey []byte
}

func newAEADVFS(masterKey []byte) (*aeadVFS, error) {
	if len(masterKey) < 32 {
		return nil, errors.New("harnessdb: master key must be at least 32 bytes")
	}
	copied := append([]byte(nil), masterKey...)
	return &aeadVFS{
		base:      vfs.Find("os"),
		masterKey: copied,
	}, nil
}

func (v *aeadVFS) Open(name string, flags vfs.OpenFlag) (vfs.File, vfs.OpenFlag, error) {
	f, outFlags, err := v.base.Open(name, flags)
	if err != nil {
		return nil, outFlags, err
	}
	wrapped, wrapErr := v.wrapFile(f)
	if wrapErr != nil {
		_ = f.Close()
		return nil, outFlags, wrapErr
	}
	return wrapped, outFlags, nil
}

func (v *aeadVFS) OpenFilename(name *vfs.Filename, flags vfs.OpenFlag) (vfs.File, vfs.OpenFlag, error) {
	f, outFlags, err := vfsutil.WrapOpenFilename(v.base, name, flags)
	if err != nil {
		return nil, outFlags, err
	}
	if flags&vfs.OPEN_MEMORY != 0 {
		return f, outFlags, nil
	}
	wrapped, wrapErr := v.wrapFile(f)
	if wrapErr != nil {
		_ = f.Close()
		return nil, outFlags, wrapErr
	}
	return wrapped, outFlags, nil
}

func (v *aeadVFS) wrapFile(base vfs.File) (*aeadPageFile, error) {
	af := &aeadPageFile{
		base:      base,
		masterKey: v.masterKey,
	}
	size, err := base.Size()
	if err != nil {
		return nil, err
	}
	if size > 0 {
		if err := af.loadHeaderLocked(); err != nil {
			return nil, err
		}
	}
	return af, nil
}

func (v *aeadVFS) Delete(name string, syncDir bool) error {
	return v.base.Delete(name, syncDir)
}

func (v *aeadVFS) Access(name string, flags vfs.AccessFlag) (bool, error) {
	return v.base.Access(name, flags)
}

func (v *aeadVFS) FullPathname(name string) (string, error) {
	return v.base.FullPathname(name)
}

// aeadPageFile encrypts and authenticates every 4 KB page of DB, WAL, and journal files.
// Intentionally omits FileMemoryMapper / FileSharedMemory so SQLite never mmaps cleartext.
type aeadPageFile struct {
	mu          sync.Mutex
	base        vfs.File
	masterKey   []byte
	initialized bool
	salt        [fileSaltSize]byte
	aead        cipher.AEAD
	logicalSize int64
}

var (
	_ vfs.FileSharedMemory       = (*aeadPageFile)(nil)
	_ vfs.FileLockState          = (*aeadPageFile)(nil)
	_ vfs.FilePersistWAL         = (*aeadPageFile)(nil)
	_ vfs.FilePowersafeOverwrite = (*aeadPageFile)(nil)
	_ vfs.FileChunkSize          = (*aeadPageFile)(nil)
	_ vfs.FileHasMoved           = (*aeadPageFile)(nil)
)

func (f *aeadPageFile) SharedMemory() vfs.SharedMemory {
	return vfsutil.WrapSharedMemory(f.base)
}

func deriveFileAEAD(masterKey, salt []byte) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, masterKey, salt, aeadHKDFInfo, chacha20poly1305.KeySize)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return chacha20poly1305.NewX(key)
}

func headerAAD(salt []byte) []byte {
	aad := make([]byte, len("obserp-hdr-v1|")+len(salt))
	copy(aad, "obserp-hdr-v1|")
	copy(aad[len("obserp-hdr-v1|"):], salt)
	return aad
}

func pageAAD(salt []byte, pageIdx int64) []byte {
	const prefix = "obserp-page-v1|"
	aad := make([]byte, len(prefix)+len(salt)+8)
	copy(aad, prefix)
	copy(aad[len(prefix):], salt)
	binary.LittleEndian.PutUint64(aad[len(prefix)+len(salt):], uint64(pageIdx))
	return aad
}

func physicalPageOffset(pageIdx int64) int64 {
	return headerTotalSize + pageIdx*physicalPageSz
}

func (f *aeadPageFile) ensureInitializedLocked() error {
	if f.initialized {
		return nil
	}
	baseSize, err := f.base.Size()
	if err != nil {
		return err
	}
	if baseSize > 0 {
		return f.loadHeaderLocked()
	}
	if _, err := rand.Read(f.salt[:]); err != nil {
		return err
	}
	aead, err := deriveFileAEAD(f.masterKey, f.salt[:])
	if err != nil {
		return err
	}
	f.aead = aead
	f.logicalSize = 0
	f.initialized = true
	return f.writeHeaderLocked(0)
}

func (f *aeadPageFile) loadHeaderLocked() error {
	var hdr [headerTotalSize]byte
	n, err := f.base.ReadAt(hdr[:], 0)
	if (err != nil && !errors.Is(err, io.EOF)) || n < headerTotalSize {
		return errCorruptOrWrongKey
	}
	copy(f.salt[:], hdr[:fileSaltSize])
	aead, err := deriveFileAEAD(f.masterKey, f.salt[:])
	if err != nil {
		return errCorruptOrWrongKey
	}
	nonce := hdr[fileSaltSize : fileSaltSize+chacha20poly1305.NonceSizeX]
	ct := hdr[fileSaltSize+chacha20poly1305.NonceSizeX:]
	pt, err := aead.Open(nil, nonce, ct, headerAAD(f.salt[:]))
	if err != nil || len(pt) != headerPlainSize || string(pt[:8]) != headerMagic {
		return errCorruptOrWrongKey
	}
	logicalSz := binary.LittleEndian.Uint64(pt[8:16])
	if logicalSz > 1<<50 {
		return errCorruptOrWrongKey
	}
	f.aead = aead
	f.logicalSize = int64(logicalSz)
	f.initialized = true
	return nil
}

func (f *aeadPageFile) writeHeaderLocked(logicalSize int64) error {
	var plain [headerPlainSize]byte
	copy(plain[:8], headerMagic)
	binary.LittleEndian.PutUint64(plain[8:16], uint64(logicalSize))

	var hdr [headerTotalSize]byte
	copy(hdr[:fileSaltSize], f.salt[:])
	nonce := hdr[fileSaltSize : fileSaltSize+chacha20poly1305.NonceSizeX]
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	sealed := f.aead.Seal(hdr[fileSaltSize+chacha20poly1305.NonceSizeX:fileSaltSize+chacha20poly1305.NonceSizeX], nonce, plain[:], headerAAD(f.salt[:]))
	if len(sealed) != headerPlainSize+f.aead.Overhead() {
		return errors.New("harnessdb: unexpected sealed header size")
	}
	_, err := f.base.WriteAt(hdr[:], 0)
	return err
}

func (f *aeadPageFile) readPageLocked(pageIdx int64) ([logicalPageSize]byte, error) {
	var plain [logicalPageSize]byte
	var phys [physicalPageSz]byte
	n, err := f.base.ReadAt(phys[:], physicalPageOffset(pageIdx))
	if err != nil && !errors.Is(err, io.EOF) {
		return plain, err
	}
	if n == 0 {
		return plain, nil
	}
	if n < physicalPageSz {
		return plain, errCorruptOrWrongKey
	}
	nonce := phys[:chacha20poly1305.NonceSizeX]
	ct := phys[chacha20poly1305.NonceSizeX:]
	out, openErr := f.aead.Open(plain[:0], nonce, ct, pageAAD(f.salt[:], pageIdx))
	if openErr != nil || len(out) != logicalPageSize {
		return [logicalPageSize]byte{}, errCorruptOrWrongKey
	}
	return plain, nil
}

func (f *aeadPageFile) writePageLocked(pageIdx int64, plain *[logicalPageSize]byte) error {
	var phys [physicalPageSz]byte
	nonce := phys[:chacha20poly1305.NonceSizeX]
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	sealed := f.aead.Seal(phys[chacha20poly1305.NonceSizeX:chacha20poly1305.NonceSizeX], nonce, plain[:], pageAAD(f.salt[:], pageIdx))
	if len(sealed) != logicalPageSize+f.aead.Overhead() {
		return errors.New("harnessdb: unexpected sealed page size")
	}
	_, err := f.base.WriteAt(phys[:], physicalPageOffset(pageIdx))
	return err
}

func (f *aeadPageFile) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("harnessdb: negative ReadAt offset")
	}
	if len(p) == 0 {
		return 0, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	if !f.initialized {
		baseSize, err := f.base.Size()
		if err != nil {
			return 0, err
		}
		if baseSize == 0 {
			return 0, io.EOF
		}
		if err := f.loadHeaderLocked(); err != nil {
			return 0, err
		}
	}

	if off >= f.logicalSize {
		return 0, io.EOF
	}
	toRead := len(p)
	hitEOF := false
	if int64(toRead) > f.logicalSize-off {
		toRead = int(f.logicalSize - off)
		hitEOF = true
	}

	copied := 0
	for copied < toRead {
		curOff := off + int64(copied)
		pageIdx := curOff / logicalPageSize
		inPage := int(curOff % logicalPageSize)
		take := min(logicalPageSize-inPage, toRead-copied)

		pageBuf, err := f.readPageLocked(pageIdx)
		if err != nil {
			return copied, err
		}
		copy(p[copied:copied+take], pageBuf[inPage:inPage+take])
		clear(pageBuf[:])
		copied += take
	}
	if hitEOF {
		return copied, io.EOF
	}
	return copied, nil
}

func (f *aeadPageFile) WriteAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("harnessdb: negative WriteAt offset")
	}
	if len(p) == 0 {
		return 0, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.ensureInitializedLocked(); err != nil {
		return 0, err
	}

	// Fill any sparse hole between old logicalSize and off with valid AEAD-sealed zero pages
	// so every written physical block carries a valid Poly1305 tag.
	firstTargetPage := off / logicalPageSize
	if off > f.logicalSize {
		gapStartPage := f.logicalSize / logicalPageSize
		for pageIdx := gapStartPage; pageIdx < firstTargetPage; pageIdx++ {
			var zero [logicalPageSize]byte
			if pageIdx*logicalPageSize < f.logicalSize {
				existing, err := f.readPageLocked(pageIdx)
				if err != nil {
					return 0, err
				}
				zero = existing
			}
			if err := f.writePageLocked(pageIdx, &zero); err != nil {
				return 0, err
			}
		}
	}

	written := 0
	for written < len(p) {
		curOff := off + int64(written)
		pageIdx := curOff / logicalPageSize
		inPage := int(curOff % logicalPageSize)
		put := min(logicalPageSize-inPage, len(p)-written)

		var pageBuf [logicalPageSize]byte
		if put < logicalPageSize && pageIdx*logicalPageSize < f.logicalSize {
			existing, err := f.readPageLocked(pageIdx)
			if err != nil {
				return written, err
			}
			pageBuf = existing
		}
		copy(pageBuf[inPage:inPage+put], p[written:written+put])
		err := f.writePageLocked(pageIdx, &pageBuf)
		clear(pageBuf[:])
		if err != nil {
			return written, err
		}
		written += put
	}

	newSize := max(f.logicalSize, off+int64(written))
	if newSize != f.logicalSize {
		f.logicalSize = newSize
		if err := f.writeHeaderLocked(newSize); err != nil {
			return written, err
		}
	}
	return written, nil
}

func (f *aeadPageFile) Truncate(size int64) error {
	if size < 0 {
		return errors.New("harnessdb: negative Truncate size")
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	if !f.initialized {
		baseSize, err := f.base.Size()
		if err != nil {
			return err
		}
		if baseSize == 0 && size == 0 {
			return nil
		}
		if err := f.ensureInitializedLocked(); err != nil {
			return err
		}
	}

	numPages := (size + logicalPageSize - 1) / logicalPageSize
	if size%logicalPageSize != 0 && size < f.logicalSize {
		lastIdx := size / logicalPageSize
		tailOffset := int(size % logicalPageSize)
		pageBuf, err := f.readPageLocked(lastIdx)
		if err != nil {
			return err
		}
		clear(pageBuf[tailOffset:])
		err = f.writePageLocked(lastIdx, &pageBuf)
		clear(pageBuf[:])
		if err != nil {
			return err
		}
	} else if size > f.logicalSize {
		oldPages := (f.logicalSize + logicalPageSize - 1) / logicalPageSize
		for pageIdx := oldPages; pageIdx < numPages; pageIdx++ {
			var zero [logicalPageSize]byte
			if err := f.writePageLocked(pageIdx, &zero); err != nil {
				return err
			}
		}
	}

	f.logicalSize = size
	if err := f.writeHeaderLocked(size); err != nil {
		return err
	}
	return f.base.Truncate(headerTotalSize + numPages*physicalPageSz)
}

func (f *aeadPageFile) Size() (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.initialized {
		baseSize, err := f.base.Size()
		if err != nil || baseSize == 0 {
			return 0, err
		}
		if err := f.loadHeaderLocked(); err != nil {
			return 0, err
		}
	}
	return f.logicalSize, nil
}

func (f *aeadPageFile) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.salt[:])
	f.masterKey = nil
	return f.base.Close()
}

func (f *aeadPageFile) Sync(flags vfs.SyncFlag) error {
	return f.base.Sync(flags)
}

func (f *aeadPageFile) Lock(lock vfs.LockLevel) error {
	return f.base.Lock(lock)
}

func (f *aeadPageFile) Unlock(lock vfs.LockLevel) error {
	return f.base.Unlock(lock)
}

func (f *aeadPageFile) CheckReservedLock() (bool, error) {
	return f.base.CheckReservedLock()
}

func (f *aeadPageFile) SectorSize() int {
	return logicalPageSize
}

func (f *aeadPageFile) DeviceCharacteristics() vfs.DeviceCharacteristic {
	return 0
}

func (f *aeadPageFile) LockState() vfs.LockLevel {
	if ls, ok := f.base.(vfs.FileLockState); ok {
		return ls.LockState()
	}
	return vfs.LOCK_NONE
}

func (f *aeadPageFile) PersistWAL() bool {
	if pw, ok := f.base.(vfs.FilePersistWAL); ok {
		return pw.PersistWAL()
	}
	return false
}

func (f *aeadPageFile) SetPersistWAL(persist bool) {
	if pw, ok := f.base.(vfs.FilePersistWAL); ok {
		pw.SetPersistWAL(persist)
	}
}

func (f *aeadPageFile) PowersafeOverwrite() bool {
	if ps, ok := f.base.(vfs.FilePowersafeOverwrite); ok {
		return ps.PowersafeOverwrite()
	}
	return false
}

func (f *aeadPageFile) SetPowersafeOverwrite(psow bool) {
	if ps, ok := f.base.(vfs.FilePowersafeOverwrite); ok {
		ps.SetPowersafeOverwrite(psow)
	}
}

func (f *aeadPageFile) ChunkSize(size int) {
	if cs, ok := f.base.(vfs.FileChunkSize); ok {
		cs.ChunkSize(size)
	}
}

func (f *aeadPageFile) HasMoved() (bool, error) {
	if hm, ok := f.base.(vfs.FileHasMoved); ok {
		return hm.HasMoved()
	}
	return false, nil
}
