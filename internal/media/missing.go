// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package media

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MissingFile is a database row whose file is absent below the directory
// MissingFiles was asked about.
//
// Table says which kind of file it is, and that is the point of the report: a
// variant (media_variants) is a scaled copy that `holzcloud thumbnails` can
// rebuild from its original, an original (media) is gone for good.
type MissingFile struct {
	// Rel is the file's place below the directory, media/<website_id>/<filename>,
	// with forward slashes. Empty when Unsafe or Quoted.
	Rel string
	// Table is "media" or "media_variants".
	Table string
	// RowID is the id in Table. WebsiteID is the website whose directory holds
	// the file; for a variant that is its media row's website.
	RowID, WebsiteID int64
	// MediaID is the media row a variant belongs to; zero for an original.
	MediaID int64
	// Label is a variant's label; OriginalName is an original's upload name.
	Label, OriginalName string
	// Filename is the name the row stores.
	Filename string
	// Unsafe marks a row whose file name does not name a file inside its
	// website directory (see oneFileName). Such a name is never joined into a
	// path, so it is reported as missing unseen.
	Unsafe bool
	// Quoted marks a row whose file was looked up and is absent, but whose
	// name holds characters that are not printed raw (see plainName): it is
	// reported with the name quoted and Rel left empty.
	Quoted bool
}

// MissingFiles reads every row of media and of media_variants and returns how
// many it checked and those whose file is absent below root, which has the
// data directory's layout — the data directory itself or a backup of it.
// Originals come first, then variants, each in id order. A variant lives in
// the directory of its media row's website.
//
// The layout is spelled once, in Path; the file's place in the report is Path
// below an empty root, so both cannot drift apart.
//
// A row whose file name does not name one file inside its website directory
// (see oneFileName) is reported as missing and Unsafe without any path being
// built from it: the database may come from a damaged or crafted backup, and
// restore.sh runs this as root. Every other name is looked up. One that
// holds characters the report must not print raw (see plainName) — an NBSP
// or a zero-width space kept from an upload's extension, a control
// character, a bidi override — is still found when it is there; only when it
// is absent does it differ, reported Quoted instead of with Rel.
//
// Only an absent file counts as missing. Any other error from looking at it —
// a permission problem, an I/O error — is returned, because "cannot tell" is
// not "not there".
func (s *Store) MissingFiles(ctx context.Context, root string) (checked int, missing []MissingFile, err error) {
	originals, err := s.originalRows(ctx)
	if err != nil {
		return 0, nil, err
	}
	variants, err := s.variantRows(ctx)
	if err != nil {
		return 0, nil, err
	}
	for _, m := range append(originals, variants...) {
		checked++
		if !oneFileName(m.Filename) {
			m.Unsafe = true
			missing = append(missing, m)
			continue
		}
		gone, err := absent(root, m.WebsiteID, m.Filename)
		if err != nil {
			return 0, nil, err
		}
		if !gone {
			continue
		}
		if plainName(m.Filename) {
			m.Rel = filepath.ToSlash(Path("", m.WebsiteID, m.Filename))
		} else {
			m.Quoted = true
		}
		missing = append(missing, m)
	}
	return checked, missing, nil
}

// oneFileName reports whether a stored file name names one file directly
// inside its website directory: not empty, not "." or "..", no "/", no
// separator of the system (a backslash on Windows; elsewhere it is part of a
// name), and no NUL, which cannot be part of a path. Only such a name is ever
// joined into a path. Whatever else it holds — bytes that are not UTF-8, an
// invisible character — is part of one name in one directory.
func oneFileName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsRune(name, '/') && !strings.ContainsRune(name, filepath.Separator) &&
		!strings.ContainsRune(name, 0)
}

// plainName reports whether a file name may be printed as it is inside the
// path of the report: valid UTF-8, nothing but printable characters, no
// backslash (which reads as a separator or an escape), and none of the
// characters oneFileName refuses.
//
// "Printable" is unicode.IsPrint: it leaves out every control character (C0,
// DEL and C1 such as NEL), the format characters (the bidi overrides, the
// zero-width space) and every space but U+0020. A bidi override printed raw
// would make the operator's terminal show another name than the one stored,
// and a newline would start a line of its own; such a name gets the quoted
// shape instead. A name GenerateFilename makes from an ordinary upload is hex
// and an extension and passes.
func plainName(name string) bool {
	if !oneFileName(name) || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if r == '/' || r == '\\' || !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// variantRows reads the media_variants table as MissingFile candidates, in id
// order, each with the website of its media row.
func (s *Store) variantRows(ctx context.Context) ([]MissingFile, error) {
	rows, err := s.DB.Read.QueryContext(ctx,
		`SELECT v.id, v.media_id, v.label, v.filename, m.website_id
		 FROM media_variants v JOIN media m ON m.id = v.media_id ORDER BY v.id`)
	if err != nil {
		return nil, fmt.Errorf("list media_variants: %w", err)
	}
	defer rows.Close()
	var out []MissingFile
	for rows.Next() {
		m := MissingFile{Table: "media_variants"}
		if err := rows.Scan(&m.RowID, &m.MediaID, &m.Label, &m.Filename, &m.WebsiteID); err != nil {
			return nil, fmt.Errorf("scan media_variants: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list media_variants: %w", err)
	}
	return out, nil
}

// originalRows reads the media table as MissingFile candidates, in id order.
func (s *Store) originalRows(ctx context.Context) ([]MissingFile, error) {
	rows, err := s.DB.Read.QueryContext(ctx,
		`SELECT id, website_id, filename, original_name FROM media ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list media: %w", err)
	}
	defer rows.Close()
	var out []MissingFile
	for rows.Next() {
		m := MissingFile{Table: "media"}
		if err := rows.Scan(&m.RowID, &m.WebsiteID, &m.Filename, &m.OriginalName); err != nil {
			return nil, fmt.Errorf("scan media: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list media: %w", err)
	}
	return out, nil
}

// absent reports whether the file Path names below root does not exist.
func absent(root string, websiteID int64, filename string) (bool, error) {
	_, err := os.Stat(Path(root, websiteID, filename))
	if err == nil {
		return false, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	return false, err
}
