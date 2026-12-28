package main

import (
	"bytes"
	"encoding/hex"
	"io"
	"net"
	"testing"
	"time"
)

func TestVNCResponse(t *testing.T) {
	// Standard DES test vector, with VNC bit-reversed key representation.
	key, _ := hex.DecodeString("c82cea9ed93dfb8f")
	block, _ := hex.DecodeString("0123456789abcdef0123456789abcdef")
	want, _ := hex.DecodeString("85e813540f0ab40585e813540f0ab405")
	got, err := vncResponse(key, block)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("response %x, err %v", got, err)
	}
}
func TestAuthenticateVNC(t *testing.T) {
	for _, accept := range []bool{true, false} {
		a, b := net.Pipe()
		a.SetDeadline(time.Now().Add(time.Second))
		b.SetDeadline(time.Now().Add(time.Second))
		done := make(chan error, 1)
		go func() {
			defer b.Close()
			buf := make([]byte, 12)
			if err := writeFull(b, []byte(rfbVersion)); err != nil {
				done <- err
				return
			}
			if _, err := io.ReadFull(b, buf); err != nil {
				done <- err
				return
			}
			if err := writeFull(b, []byte{1, 2}); err != nil {
				done <- err
				return
			}
			if _, err := io.ReadFull(b, buf[:1]); err != nil {
				done <- err
				return
			}
			if buf[0] != 2 {
				done <- io.ErrUnexpectedEOF
				return
			}
			challenge := make([]byte, 16)
			if err := writeFull(b, challenge); err != nil {
				done <- err
				return
			}
			response := make([]byte, 16)
			if _, err := io.ReadFull(b, response); err != nil {
				done <- err
				return
			}
			want, _ := vncResponse([]byte("test123"), challenge)
			if !bytes.Equal(response, want) {
				done <- io.ErrUnexpectedEOF
				return
			}
			status := []byte{0, 0, 0, 0}
			if !accept {
				status[3] = 1
			}
			done <- writeFull(b, status)
		}()
		err := authenticateVNC(a, []byte("test123"))
		a.Close()
		if e := <-done; e != nil {
			t.Fatal(e)
		}
		if (err == nil) != accept {
			t.Fatalf("accept %v: %v", accept, err)
		}
	}
}
func TestBrowserHandshake(t *testing.T) {
	r := bytes.NewReader(append([]byte(rfbVersion), 1, 1))
	var w bytes.Buffer
	if err := browserHandshake(r, &w); err != nil {
		t.Fatal(err)
	}
	want := append([]byte(rfbVersion), 1, 1, 0, 0, 0, 0)
	if !bytes.Equal(w.Bytes(), want) || r.Len() != 1 {
		t.Fatal("wrong handshake or client init consumed")
	}
}
