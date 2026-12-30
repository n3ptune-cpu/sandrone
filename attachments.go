package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Files are opaque data. Never execute, extract, or serve them as web content.
const maxInputBytes = 8 << 20

var safeExtension = regexp.MustCompile("^[.][a-z0-9]{1,10}$")

func inputName(name string) (string, error) {
	if name == "" || len(name) > 240 || strings.ContainsAny(name, "/\\\x00\r\n") {
		return "", fmt.Errorf("invalid file name")
	}
	for _, c := range name {
		if c < 32 || c == 127 {
			return "", fmt.Errorf("invalid file name")
		}
	}
	ext := strings.ToLower(filepath.Ext(name))
	if !safeExtension.MatchString(ext) {
		ext = ".bin"
	}
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		return "", e
	}
	return "sandrone-input-" + hex.EncodeToString(nonce[:]) + ext, nil
}
func uploadInput(w http.ResponseWriter, r *http.Request) {
	// Administrator authentication and strict same-origin checks are enforced by serve.
	pair, e := requestedPair(r)
	if e != nil {
		fail(w, 400, e.Error())
		return
	}
	name, e := inputName(r.URL.Query().Get("name"))
	if e != nil {
		fail(w, 400, "Invalid file name")
		return
	}
	if r.ContentLength <= 0 || r.ContentLength > maxInputBytes {
		fail(w, 413, "Choose a nonempty file of at most 8 MiB")
		return
	}
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	if !checkPair(r.Context(), pair) || !sandboxIdle(r.Context(), pair.Sandbox) {
		fail(w, 409, "Select a ready, idle workspace before uploading")
		return
	}
	dir, e := os.MkdirTemp("", "sandrone-input-")
	if e != nil {
		fail(w, 500, "Cannot create input staging area")
		return
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, name)
	f, e := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		fail(w, 500, "Cannot stage input")
		return
	}
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(f, h), http.MaxBytesReader(w, r.Body, maxInputBytes))
	closeErr := f.Close()
	if e != nil || closeErr != nil || n != r.ContentLength {
		fail(w, 400, "Incomplete or oversized upload")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 180*time.Second)
	defer cancel()
	if !checkPair(ctx, pair) || !sandboxIdle(ctx, pair.Sandbox) {
		fail(w, 409, "Workspace changed during upload")
		return
	}

	// Validate image headers locally. NOCA handles the original file.
	data, e := os.ReadFile(p)
	if e != nil {
		fail(w, 500, "Cannot inspect staged input")
		return
	}
	imageInfo, isImage, imageErr := inspectImage(data)
	if imageErr != nil {
		fail(w, 415, imageErr.Error())
		return
	}
	if isImage {
		name = strings.TrimSuffix(name, filepath.Ext(name)) + imageInfo.Extension
	}
	dest := "/app/workspace/" + name
	_, e = runArgsTimeout(ctx, 120*time.Second, "-o", "json", "sandbox", "upload", pair.Sandbox, p, dest)
	if e != nil {
		fail(w, 502, "NOCA upload not confirmed. Inspect this path before retrying: "+dest)
		return
	}
	receipt := map[string]any{
		"path": dest, "bytes": n, "sha256": hex.EncodeToString(h.Sum(nil)), "sandbox": pair.Sandbox,
		"is_image": isImage,
	}
	if isImage {
		receipt["media_type"] = imageInfo.MediaType
		receipt["width"], receipt["height"] = imageInfo.Width, imageInfo.Height
	}
	writeJSON(w, 200, receipt)
}
func transferHistory(w http.ResponseWriter, r *http.Request) {
	pair, e := requestedPair(r)
	if e != nil {
		fail(w, 400, e.Error())
		return
	}
	id := r.URL.Query().Get("id")
	if !idPattern.MatchString(id) {
		fail(w, 400, "Invalid task ID")
		return
	}
	if !lock(r.Context()) {
		return
	}
	defer func() { <-gate }()
	if !checkPair(r.Context(), pair) {
		fail(w, 409, "Workspace binding unavailable")
		return
	}
	b, e := runArgs(r.Context(), "-o", "json", "transfer", "list", pair.Sandbox, "--task-id", id)
	if e != nil || !json.Valid(b) {
		fail(w, 502, "Transfer inventory unavailable")
		return
	}
	// Broker metadata only. No arbitrary host file access.
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+id+"-transfers.json\"")
	_, _ = w.Write(b)
}
