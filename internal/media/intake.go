// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package media

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"os"
	"path/filepath"
	"strconv"

	"github.com/holzcloud/holzcloud-cms/internal/tmplmgr"
)

// Taking a file in, once, for every path that takes one in.
//
// The administration's upload does MIME by magic bytes, refuses an SVG that
// loads from somebody else's server, strips EXIF, bounds the size, writes to
// the website's own directory and refuses a duplicate by hash. Every one of
// those exists because of something that went wrong, and every one of them
// matters more for a file a STRANGER sends than for one the operator chose:
// an attachment on a contact form is an upload from the internet.
//
// So the chain lives here and the admin handler calls it, rather than a second
// copy growing beside it that is right on the day it is written.

// Refusal is why a file was not taken.
//
// A reason and its argument, never a finished sentence. The same shape
// field.Reason and the contact form's refusal have, and for the same reason:
// the two callers have two different readers. The administration's upload is
// read by the operator, in the operator's language; an attachment on a public
// form is read by a visitor, in the language of the page. A sentence made here
// would be made before anybody knows which.
type Refusal struct {
	// Code names the reason. Nobody reads it.
	Code string
	// Arg fills the one placeholder the sentence may have: the kind that was
	// refused, or the limit in megabytes.
	Arg any
}

// Error lets a Refusal travel as an error where one is expected. The text is
// the source language and is meant for a log, never for a screen — a screen
// gets the sentence its own caller looked up.
func (r Refusal) Error() string { return "media: " + r.Code }

// The reasons Check can give.
const (
	RefusedKind   = "kind"
	RefusedSize   = "size"
	RefusedRead   = "read"
	RefusedSVGRef = "svg-external"
)

// Limits are what a path is willing to take.
type Limits struct {
	// Image bounds everything that is not a video.
	Image int64
	// Video bounds an mp4, which may legitimately weigh more.
	Video int64
}

// For returns the limit that applies to one kind.
func (l Limits) For(mimeType string) int64 {
	if mimeType == "video/mp4" {
		return l.Video
	}
	return l.Image
}

// Intake is one file on its way in, checked but not yet stored.
//
// The two halves are separate on purpose. A contact form has to run its spam
// traps on the fields BEFORE anything reaches the disk, or a robot with a
// five-megabyte attachment fills the disk whatever the traps decide. Check
// first, Keep second, and a submission that is refused simply never calls Keep.
type Intake struct {
	// MimeType is what the bytes say, not what the browser claimed.
	MimeType string
	// OriginalName is the name the sender's computer gave it.
	OriginalName string
	// Filename is the name it will have here: a fresh one, so two senders
	// cannot collide and nobody can choose a path.
	Filename string
	// Size is the number of bytes read, by Check or CheckStream; never what
	// the sender claimed.
	Size int64

	content []byte
	limit   int64
	// spool is the path of the file CheckStream copied the bytes to. When it is
	// set, content is empty and KeepFor reads the file instead.
	spool string
}

// Check reads one uploaded file and says whether it may be stored.
//
// Nothing is written. The bytes are held in memory, bounded by the limit that
// applies to their kind, so a caller that decides against keeping the file has
// left nothing behind.
func Check(file multipart.File, header *multipart.FileHeader, limits Limits) (*Intake, error) {
	// The kind comes from the bytes and never from the Content-Type the browser
	// sent, which is whatever the sender decided to write there.
	mimeType, err := ValidateMIME(file, header.Filename)
	if err != nil {
		return nil, kindRefusal(err)
	}
	limit := limits.For(mimeType)
	if header.Size > limit {
		return nil, Refusal{Code: RefusedSize, Arg: limit >> 20}
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, Refusal{Code: RefusedRead}
	}

	// An SVG is markup and can pull a stylesheet or an image from another
	// server, which the template upload already refuses. The same scanner runs
	// here, so the rule holds for every path a file comes in by.
	if mimeType == "image/svg+xml" {
		content, err := io.ReadAll(io.LimitReader(file, limit+1))
		if err != nil {
			return nil, Refusal{Code: RefusedRead}
		}
		if refs := tmplmgr.CheckExternalRefs("upload.svg", string(content)); len(refs) > 0 {
			return nil, Refusal{Code: RefusedSVGRef, Arg: refs[0].URL}
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return nil, Refusal{Code: RefusedRead}
		}
	}

	content, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, Refusal{Code: RefusedRead}
	}
	if int64(len(content)) > limit {
		return nil, Refusal{Code: RefusedSize, Arg: limit >> 20}
	}

	return &Intake{
		MimeType:     mimeType,
		OriginalName: header.Filename,
		Filename:     GenerateFilename(header.Filename),
		Size:         int64(len(content)),
		content:      content,
		limit:        limit,
	}, nil
}

// Keep writes the file and records it.
//
// It returns the existing record when the same bytes are already stored for
// this website: the same file twice is almost always an accident, and letting
// the card fill with copies nobody can tell apart is worse than saying so.
func (in *Intake) Keep(ctx context.Context, store *Store, websiteID int64, dataDir string) (m *Media, existed bool, err error) {
	return in.KeepFor(ctx, store, websiteID, "", dataDir)
}

// KeepFor is Keep for a plugin's form, "" for the operator: the file is
// stored as the plugin's (CreateForPlugin), and the same bytes are found
// again only among that plugin's files (FindByHashFor).
func (in *Intake) KeepFor(ctx context.Context, store *Store, websiteID int64, pluginID, dataDir string) (m *Media, existed bool, err error) {
	pending, err := in.KeepPending(ctx, store, websiteID, pluginID, dataDir)
	if err != nil {
		return nil, false, err
	}
	if err := pending.Commit(); err != nil {
		return nil, false, err
	}
	return pending.Media, pending.Existed, nil
}

// Pending is a file that is written and recorded, but whose record nobody else
// can see yet: KeepFor in two halves, for a caller that may still decide
// against the file after it is written.
//
// A public form's keep is that caller. It runs past the plugin's call, and when
// the call has answered without the file the file has to go again. Deleting a
// record once it is committed is not safe: another
// keep of the same bytes may already have been answered with it as a file that
// existed, and its message would name a file that is gone. So the record is
// written in a transaction that is committed only
// once the caller knows the file is wanted, and rolled back otherwise. A record
// that is never committed was never there, and a transaction that outlives its
// context is rolled back without anybody having to ask (I-7).
//
// The transaction holds the database's one write connection, so a Pending is
// settled at once, by one Commit or Abandon; every later call does nothing.
type Pending struct {
	// Media is the record: the new one, or the one stored before for the same
	// bytes.
	Media *Media
	// Existed says Media was stored before. Nothing of this keep is left on
	// the disk or in the database then, and Commit and Abandon do nothing.
	Existed bool

	tx       *sql.Tx
	destPath string
}

// KeepPending writes the file and records it, uncommitted. See Pending.
func (in *Intake) KeepPending(ctx context.Context, store *Store, websiteID int64, pluginID, dataDir string) (*Pending, error) {
	// EXIF, XMP and IPTC come off before anything reaches the disk. A photograph
	// taken at home otherwise publishes the photographer's address, and the
	// media route serves the stored bytes verbatim for a year.
	var source io.Reader
	var stripErr error
	switch {
	case in.spool == "":
		source, stripErr = PrepareUpload(bytes.NewReader(in.content), in.MimeType, in.limit)
	case needsStrip(in.MimeType):
		// The spool file is exactly the bytes CheckStream counted, so it is
		// read into a buffer of its own size, once. io.ReadAll would grow one
		// by doubling, about twice the file.
		raw, err := readSpool(in.spool, in.limit)
		if err != nil {
			return nil, fmt.Errorf("upload failed: %w", err)
		}
		source, stripErr = prepareBytes(raw, in.MimeType)
	default:
		// Nothing to strip: the file streams from the spool to its place.
		f, err := os.Open(in.spool)
		if err != nil {
			return nil, fmt.Errorf("upload failed: %w", err)
		}
		defer f.Close()
		source = f
	}
	if source == nil {
		return nil, fmt.Errorf("upload failed: %w", stripErr)
	}
	warnUnstripped(in.MimeType, stripErr)

	destPath := filepath.Join(dataDir, "media", strconv.FormatInt(websiteID, 10), in.Filename)
	written, hash, err := StoreFile(source, destPath, in.limit)
	if err != nil {
		return nil, fmt.Errorf("upload failed: %w", err)
	}

	// The lookup runs in the transaction too: on the write connection, it sees
	// every record committed before, and none can be committed while it runs.
	tx, err := store.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		os.Remove(destPath)
		return nil, fmt.Errorf("create media record: %w", err)
	}
	if existing, err := findByHash(ctx, tx, websiteID, pluginID, hash); err != nil {
		tx.Rollback()
		os.Remove(destPath)
		return nil, err
	} else if existing != nil {
		tx.Rollback()
		os.Remove(destPath)
		return &Pending{Media: existing, Existed: true}, nil
	}

	// The bytes actually written, never the size the sender claimed.
	id, err := insertMedia(ctx, tx, websiteID, pluginID, in.Filename, in.OriginalName, in.MimeType, written, hash)
	if err == nil {
		var m *Media
		if m, err = getByID(ctx, tx, id); err == nil && m != nil {
			return &Pending{Media: m, tx: tx, destPath: destPath}, nil
		}
		if err == nil {
			err = ErrNotFound
		}
	}
	tx.Rollback()
	os.Remove(destPath)
	return nil, fmt.Errorf("create media record: %w", err)
}

// Commit makes the record visible. If that fails, the file goes too.
func (s *Pending) Commit() error {
	if s.tx == nil {
		return nil
	}
	tx := s.tx
	s.tx = nil
	if err := tx.Commit(); err != nil {
		os.Remove(s.destPath)
		return fmt.Errorf("create media record: %w", err)
	}
	return nil
}

// Abandon takes the record back and removes the file. A record found for the
// same bytes (Existed) is somebody else's and stays.
func (s *Pending) Abandon() {
	if s.tx == nil {
		return
	}
	tx := s.tx
	s.tx = nil
	tx.Rollback()
	os.Remove(s.destPath)
}

// StoreStripped removes the camera data from a file and stores it at destPath.
// It returns the size and the SHA-256 of the stored bytes, which are what a
// record of the file has to carry.
//
// data may be modified in place: the MP4 strip does that.
//
// This is for a file whose name is already decided, such as one from a website
// archive. An upload goes through Intake. It lives in this file so that the
// strip and the store stay together.
func StoreStripped(data []byte, mimeType, destPath string, maxSize int64) (int64, string, error) {
	source, stripErr := prepareBytes(data, mimeType)
	warnUnstripped(mimeType, stripErr)
	return StoreFile(source, destPath, maxSize)
}

// warnUnstripped reports a strip that failed, and does nothing for err == nil.
//
// A strip that failed is not an upload that failed: the file is stored as it
// came, which is what PrepareUpload documents. But the operator learns of it,
// because that file may still carry its camera data. The kind and the error,
// never the sender's file name.
func warnUnstripped(mimeType string, err error) {
	if err != nil {
		slog.Warn("upload: camera metadata could not be removed; the file is stored as it came",
			"mime", mimeType, "error", err)
	}
}

// readSpool reads a spool file whole into a buffer of its size, and refuses
// one over limit: the file was written by CheckStream and is never larger, so
// a larger one is not the file that was checked.
func readSpool(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("the spool file is %d bytes, over the limit of %d", info.Size(), limit)
	}
	raw := make([]byte, info.Size())
	if _, err := io.ReadFull(f, raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// Path is where Keep put the file, for a caller that has more to do with it.
func Path(dataDir string, websiteID int64, filename string) string {
	return filepath.Join(dataDir, "media", strconv.FormatInt(websiteID, 10), filename)
}
