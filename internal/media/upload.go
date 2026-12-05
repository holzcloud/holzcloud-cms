// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package media

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// allowedMIME is the set of permitted MIME types for media uploads.
var allowedMIME = map[string]bool{
	"image/jpeg":      true,
	"image/png":       true,
	"image/gif":       true,
	"image/webp":      true,
	"image/svg+xml":   true,
	"application/pdf": true,
	// A video of one's own, not an embedded one. The "Video" block shows it in
	// a <video> element from this server — exactly what makes embedding YouTube
	// impossible without breaking the rule.
	"video/mp4": true,
}

// ValidateMIME reads the first 512 bytes to detect MIME type via magic bytes.
// For SVG files, it also checks the file extension as a fallback since
// http.DetectContentType may return text/xml or text/plain for SVGs.
// The reader is seeked back to start after reading.
func ValidateMIME(file io.ReadSeeker, originalName string) (string, error) {
	buf := make([]byte, 512)
	n, err := file.Read(buf)
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("read file header: %w", err)
	}
	head := buf[:n]

	detected := http.DetectContentType(head)

	// Seek back to start for subsequent copy
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("seek to start: %w", err)
	}

	// Check if detected MIME is allowed
	if allowedMIME[detected] {
		return detected, nil
	}

	// SVG fallback: DetectContentType returns text/xml or text/plain for SVGs.
	// The extension alone is not enough — accepting any text/* under a .svg name
	// lets an HTML document through, which is then served inline from our own
	// origin. The content must actually open an <svg> root element.
	if strings.ToLower(filepath.Ext(originalName)) == ".svg" &&
		strings.HasPrefix(detected, "text/") && looksLikeSVG(head) {
		return "image/svg+xml", nil
	}

	return "", DisallowedTypeError{Detected: detected}
}

// DisallowedTypeError is ValidateMIME's answer for a kind that may not be
// uploaded. Detected is the type the bytes were read as, which is what a
// refusal names (kindRefusal); the message is for the log.
type DisallowedTypeError struct{ Detected string }

func (e DisallowedTypeError) Error() string { return "disallowed MIME type: " + e.Detected }

// kindRefusal is the refusal for an error of ValidateMIME. Its argument goes
// into a translated sentence, so it is the detected type alone, never a Go
// error string.
func kindRefusal(err error) Refusal {
	var disallowed DisallowedTypeError
	if errors.As(err, &disallowed) {
		return Refusal{Code: RefusedKind, Arg: disallowed.Detected}
	}
	return Refusal{Code: RefusedRead}
}

// looksLikeSVG reports whether the sniffed header opens an SVG document,
// ignoring a leading XML declaration, doctype, comments and whitespace.
func looksLikeSVG(head []byte) bool {
	s := strings.ToLower(string(head))
	for {
		s = strings.TrimLeft(s, " \t\r\n")
		switch {
		case strings.HasPrefix(s, "<?xml"), strings.HasPrefix(s, "<!doctype"), strings.HasPrefix(s, "<!--"):
			end := strings.IndexByte(s, '>')
			if end < 0 {
				return false
			}
			s = s[end+1:]
		case strings.HasPrefix(s, "<svg"):
			return true
		default:
			return false
		}
	}
}

// GenerateFilename creates a unique filename with a 16-byte random hex prefix
// and the original file extension.
func GenerateFilename(originalName string) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	prefix := hex.EncodeToString(b)
	ext := strings.ToLower(filepath.Ext(originalName))
	return prefix + ext
}

// StoreFile writes a file to disk with a size limit enforced via io.LimitReader.
//
// It returns the number of bytes actually written — the multipart header's Size
// is client-supplied — and the SHA-256 of those bytes. The hash rides along on a
// pass over data that is being copied anyway, so it is effectively free.
//
// The bytes go to a file of their own beside destPath and are renamed to it
// once they are complete, so destPath holds the whole file or nothing: a keep
// the process does not live to finish leaves at
// most a partial file, which SweepPartials removes at the next start, and
// never a half-written one under a media name.
func StoreFile(file io.Reader, destPath string, maxSize int64) (int64, string, error) {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, "", fmt.Errorf("create media dir: %w", err)
	}

	out, partial, err := createPartial(dir)
	if err != nil {
		return 0, "", fmt.Errorf("create file: %w", err)
	}
	fail := func(err error) (int64, string, error) {
		out.Close()
		os.Remove(partial)
		return 0, "", err
	}

	digest := sha256.New()
	limited := io.LimitReader(file, maxSize+1)
	written, err := io.Copy(io.MultiWriter(out, digest), limited)
	if err != nil {
		return fail(fmt.Errorf("write file: %w", err))
	}
	if written > maxSize {
		return fail(fmt.Errorf("file exceeds maximum size of %d bytes", maxSize))
	}
	if err := out.Close(); err != nil {
		os.Remove(partial)
		return 0, "", fmt.Errorf("write file: %w", err)
	}
	if err := os.Rename(partial, destPath); err != nil {
		os.Remove(partial)
		return 0, "", fmt.Errorf("write file: %w", err)
	}
	return written, hex.EncodeToString(digest.Sum(nil)), nil
}

// partialPrefix starts the name of a file StoreFile is still writing. A dot
// name, which no generated media name has (GenerateFilename), and which no
// record points at, so the media route never serves one.
const partialPrefix = ".part-"

// createPartial creates a new, empty file in dir to write a file into, with
// the mode os.Create gives, so a renamed file has the mode it always had.
func createPartial(dir string) (*os.File, string, error) {
	for range 4 {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		name := filepath.Join(dir, partialPrefix+hex.EncodeToString(b))
		f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o666)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return f, name, err
	}
	return nil, "", errors.New("no free name for a partial file")
}

// SweepPartials removes the files StoreFile left half-written in the media
// directories of every website, when they are older than olderThan, and says
// how many went. At start nothing can be in flight and the caller passes 0.
func SweepPartials(dataDir string, olderThan time.Duration) (int, error) {
	sites, err := os.ReadDir(filepath.Join(dataDir, "media"))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("sweep partial media files: %w", err)
	}
	cutoff := time.Now().Add(-olderThan)
	removed := 0
	for _, site := range sites {
		if !site.IsDir() {
			continue
		}
		siteDir := filepath.Join(dataDir, "media", site.Name())
		entries, err := os.ReadDir(siteDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), partialPrefix) || e.IsDir() {
				continue
			}
			info, err := e.Info()
			if err != nil || info.ModTime().After(cutoff) {
				continue
			}
			if err := os.Remove(filepath.Join(siteDir, e.Name())); err == nil {
				removed++
			}
		}
	}
	return removed, nil
}

// PrepareUpload reads an upload into memory and removes camera metadata.
//
// Stripping needs the whole file, so this is bounded by maxSize, which the
// caller has already applied to the request body. Types that carry no metadata
// worth removing stream straight through and never reach memory.
//
// A strip failure is not an upload failure: the original bytes are returned and
// the caller logs it. Refusing an upload because a JPEG had an unusual segment
// chain would be worse than the metadata.
func PrepareUpload(file io.Reader, mimeType string, maxSize int64) (io.Reader, error) {
	if !needsStrip(mimeType) {
		return file, nil
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return nil, fmt.Errorf("read upload: %w", err)
	}
	return prepareBytes(raw, mimeType)
}

// needsStrip says whether a kind carries camera metadata that has to come off,
// which means reading the file whole.
func needsStrip(mimeType string) bool {
	switch mimeType {
	case "image/jpeg", "image/png", "image/webp", "video/mp4":
		return true
	}
	return false
}

// prepareBytes is PrepareUpload for a file already in memory.
func prepareBytes(raw []byte, mimeType string) (io.Reader, error) {
	if mimeType == "video/mp4" {
		// The same rule as for a photo: where it was taken and on what device
		// leave the file before it lies on the disk. See mp4.go for why nothing
		// gets shorter in the process; the strip works in place.
		return bytes.NewReader(StripMP4Metadata(raw)), nil
	}
	stripped, err := StripMetadata(raw, mimeType)
	if err != nil {
		return bytes.NewReader(raw), err
	}
	return bytes.NewReader(stripped), nil
}
