package main

import (
	"crypto/des"
	"fmt"
	"io"
	"math/bits"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const rfbVersion = "RFB 003.008\n"

func writeFull(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

// The existing TigerVNC session uses RFB 3.8 with classic VNC authentication.
// Terminate its authentication here; never deliver the secret to the browser.
func vncResponse(password []byte, challenge []byte) ([]byte, error) {
	if len(password) == 0 || len(challenge) != 16 {
		return nil, fmt.Errorf("invalid VNC credential/challenge")
	}
	var key [8]byte
	for i := 0; i < len(key) && i < len(password); i++ {
		key[i] = bits.Reverse8(password[i])
	}
	cipher, err := des.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	out := make([]byte, 16)
	cipher.Encrypt(out[:8], challenge[:8])
	cipher.Encrypt(out[8:], challenge[8:])
	return out, nil
}
func authenticateVNC(c io.ReadWriter, password []byte) error {
	version := make([]byte, 12)
	if _, err := io.ReadFull(c, version); err != nil {
		return err
	}
	if string(version) != rfbVersion {
		return fmt.Errorf("unsupported VNC protocol version")
	}
	if err := writeFull(c, []byte(rfbVersion)); err != nil {
		return err
	}
	var count [1]byte
	if _, err := io.ReadFull(c, count[:]); err != nil {
		return err
	}
	if count[0] == 0 {
		return fmt.Errorf("VNC server rejected connection")
	}
	types := make([]byte, int(count[0]))
	if _, err := io.ReadFull(c, types); err != nil {
		return err
	}
	found := false
	for _, t := range types {
		if t == 2 {
			found = true
		}
	}
	if !found {
		return fmt.Errorf("VNC server does not offer VncAuth")
	}
	if err := writeFull(c, []byte{2}); err != nil {
		return err
	}
	challenge := make([]byte, 16)
	if _, err := io.ReadFull(c, challenge); err != nil {
		return err
	}
	response, err := vncResponse(password, challenge)
	if err != nil {
		return err
	}
	if err = writeFull(c, response); err != nil {
		return err
	}
	var status [4]byte
	if _, err := io.ReadFull(c, status[:]); err != nil {
		return err
	}
	if status != [4]byte{} {
		return fmt.Errorf("VNC authentication rejected; check stored password")
	}
	return nil
}
func desktopPassword() ([]byte, error) {
	p := filepath.Join(filepath.Dir(os.Getenv("CONSOLE_SECRET_FILE")), "vnc-password")
	raw, err := readPrivateCredential(p, 1024)
	if err != nil {
		return nil, fmt.Errorf("VNC credential unavailable")
	}
	defer clear(raw)
	password := strings.TrimSuffix(string(raw), "\n")
	if password == "" || strings.ContainsAny(password, "\x00\r\n") {
		return nil, fmt.Errorf("invalid VNC credential")
	}
	return []byte(password), nil
}
func dialDesktop() (net.Conn, error) {
	password, err := desktopPassword()
	if err != nil {
		return nil, err
	}
	defer clear(password)
	c, err := net.DialTimeout("tcp", "127.0.0.1:15941", 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("desktop tunnel unavailable")
	}
	_ = c.SetDeadline(time.Now().Add(8 * time.Second))
	if err = authenticateVNC(c, password); err != nil {
		c.Close()
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}

// Only the already authenticated, same-origin HTTPS WebSocket receives RFB
// security type None. The upstream VNC listener remains password protected.
func browserHandshake(r io.Reader, w io.Writer) error {
	if err := writeFull(w, []byte(rfbVersion)); err != nil {
		return err
	}
	version := make([]byte, 12)
	if _, err := io.ReadFull(r, version); err != nil {
		return err
	}
	if string(version) != rfbVersion {
		return fmt.Errorf("unsupported browser RFB version")
	}
	if err := writeFull(w, []byte{1, 1}); err != nil {
		return err
	}
	var choice [1]byte
	if _, err := io.ReadFull(r, choice[:]); err != nil {
		return err
	}
	if choice[0] != 1 {
		return fmt.Errorf("unsupported browser RFB auth choice")
	}
	return writeFull(w, []byte{0, 0, 0, 0})
}
