// Package backupcrypto implements the interoperable age backup format.
package backupcrypto

import (
	"errors"
	"io"
	"unicode/utf8"

	"filippo.io/age"
)

const WorkFactor = 18
const MaxPlaintext = 512 * 1024 * 1024
const MaxCiphertext = MaxPlaintext + 256*1024

var ErrAuthentication = errors.New("backup authentication failed; check the passphrase and file; nothing was restored")

func ValidatePassphrase(passphrase string) error {
	if len(passphrase) < 12 || len(passphrase) > 1024 || !utf8.ValidString(passphrase) {
		return errors.New("backup passphrase must be 12 to 1024 UTF-8 bytes; use randomly chosen words")
	}
	return nil
}

func Encrypt(dst io.Writer, src io.Reader, passphrase string) error {
	if err := ValidatePassphrase(passphrase); err != nil {
		return err
	}
	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return errors.New("backup encryption failed")
	}
	recipient.SetWorkFactor(WorkFactor)
	encrypted, err := age.Encrypt(dst, recipient)
	if err != nil {
		return errors.New("backup encryption failed")
	}
	size, err := io.Copy(encrypted, io.LimitReader(src, MaxPlaintext+1))
	if err != nil {
		return errors.New("backup encryption failed")
	}
	if size > MaxPlaintext {
		return errors.New("backup exceeds the 512 MiB plaintext limit")
	}
	if err := encrypted.Close(); err != nil {
		return errors.New("backup encryption failed")
	}
	return nil
}

// Decrypt must finish successfully before the staged output reaches any restore tool.
func Decrypt(dst io.Writer, src io.Reader, passphrase string) error {
	if err := ValidatePassphrase(passphrase); err != nil {
		return ErrAuthentication
	}
	identity, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return ErrAuthentication
	}
	identity.SetMaxWorkFactor(WorkFactor)
	decrypted, err := age.Decrypt(io.LimitReader(src, MaxCiphertext+1), identity)
	if err != nil {
		return ErrAuthentication
	}
	size, err := io.Copy(dst, io.LimitReader(decrypted, MaxPlaintext+1))
	if err != nil {
		return ErrAuthentication
	}
	if size > MaxPlaintext {
		return errors.New("backup exceeds the 512 MiB plaintext limit")
	}
	return nil
}
