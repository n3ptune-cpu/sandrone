package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Host/user-bound systemd credentials. Never write a second plaintext key.
// A present encrypted file takes precedence; decryption errors fail closed.
func credentialName(path string) string {
	h := sha256.Sum256([]byte(filepath.Base(path)))
	return "sandrone-" + hex.EncodeToString(h[:])
}

var systemdCredential = func(path string, input []byte, encrypt bool) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	args := []string{"--user", "decrypt", "--name=" + credentialName(path), "-", "-"}
	if encrypt {
		args = []string{"--user", "encrypt", "--name=" + credentialName(path), "--with-key=auto", "-", "-"}
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/systemd-creds", args...)
	cmd.Stdin = bytes.NewReader(input)
	cmd.Stderr = io.Discard
	var out limitedBuffer
	out.limit = 64 << 10
	cmd.Stdout = &out
	if cmd.Run() != nil || out.Len() == 0 {
		return nil, errors.New("systemd credential unavailable")
	}
	return out.Bytes(), nil
}

func privateFile(path string, limit int64) ([]byte, error) {
	st, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() < 1 || st.Size() > limit {
		return nil, errors.New("invalid private credential file")
	}
	return os.ReadFile(path)
}
func encryptedExists(path string) bool { _, e := os.Lstat(path + ".cred"); return !os.IsNotExist(e) }
func readPrivateCredential(path string, limit int64) ([]byte, error) {
	if !encryptedExists(path) {
		return privateFile(path, limit)
	}
	sealed, e := privateFile(path+".cred", 64<<10)
	if e != nil {
		return nil, e
	}
	raw, e := systemdCredential(path, sealed, false)
	if e != nil {
		return nil, e
	}
	if len(raw) == 0 || int64(len(raw)) > limit {
		clear(raw)
		return nil, errors.New("invalid decrypted credential")
	}
	return raw, nil
}
func writePrivateAtomic(path string, raw []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".credential-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, e = f.Write(raw); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
func writePrivateCredential(path string, raw []byte, encrypt bool) error {
	if !encrypt {
		return writePrivateAtomic(path, raw)
	}
	sealed, e := systemdCredential(path, raw, true)
	if e != nil {
		return e
	}
	check, e := systemdCredential(path, sealed, false)
	if e != nil {
		return e
	}
	defer clear(check)
	if !bytes.Equal(check, raw) {
		return errors.New("credential round trip failed")
	}
	if e = writePrivateAtomic(path+".cred", sealed); e != nil {
		return e
	}
	// If migration was interrupted, remove the stale plaintext only after the
	// encrypted replacement has been verified and atomically installed.
	if e = os.Remove(path); e != nil && !os.IsNotExist(e) {
		return errors.New("encrypted credential saved but stale plaintext could not be removed")
	}
	return nil
}
