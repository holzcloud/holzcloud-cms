// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/db"
)

const timeLayout = "2006-01-02T15:04:05Z"

// Store handles SQL operations for media files.
type Store struct {
	DB *db.DB
}

// NewStore creates a new media store.
func NewStore(database *db.DB) *Store {
	return &Store{DB: database}
}

// columns are the media table's own columns in the order scan reads them.
// Queries do not use it directly but through projection, which is the single
// source of what scan reads, so a field added to the model cannot be forgotten
// in one query and silently scan as its zero value.
const columns = `id, website_id, filename, original_name, mime_type, size_bytes, created_at, alt_text, caption, content_hash, width, height, crop_ratio, crop_zoom, crop_rotation, focus_x, focus_y, version`

// projection is what every media read selects: the table's columns, qualified,
// and the stored name of the thumbnail.
//
// The thumbnail name rides in the same row so a grid of forty cards costs one
// query, not forty-one. The qualifier on the correlated id is not optional: an
// unqualified id inside the subquery would bind to media_variants.id. The
// unique (media_id, label) index makes the lookup a point read.
func projection(table string) string {
	return prefixed(table) + `, COALESCE((SELECT v.filename FROM media_variants v
		WHERE v.media_id = ` + table + `.id AND v.label = 'thumb'), '')`
}

func scan(row interface{ Scan(...any) error }) (*Media, error) {
	var m Media
	var createdAt string
	if err := row.Scan(&m.ID, &m.WebsiteID, &m.Filename, &m.OriginalName, &m.MimeType,
		&m.SizeBytes, &createdAt, &m.AltText, &m.Caption, &m.ContentHash,
		&m.Width, &m.Height,
		&m.Crop.Ratio, &m.Crop.Zoom, &m.Crop.Rotation, &m.Crop.FocusX, &m.Crop.FocusY,
		&m.Version, &m.ThumbFilename); err != nil {
		return nil, err
	}
	m.CreatedAt, _ = time.Parse(timeLayout, createdAt)
	return &m, nil
}

// Create inserts a new media record of the operator's own.
func (s *Store) Create(ctx context.Context, websiteID int64, filename, originalName, mimeType string, sizeBytes int64, contentHash string) (*Media, error) {
	return s.CreateForPlugin(ctx, websiteID, "", filename, originalName, mimeType, sizeBytes, contentHash)
}

// CreateForPlugin inserts a new media record stored for a plugin — a form's
// attachment — or for the operator when pluginID is "". The owner is set
// here and never afterwards: it is what DeleteOwned checks a plugin's claim
// against.
func (s *Store) CreateForPlugin(ctx context.Context, websiteID int64, pluginID, filename, originalName, mimeType string, sizeBytes int64, contentHash string) (*Media, error) {
	id, err := insertMedia(ctx, s.DB.Write, websiteID, pluginID, filename, originalName, mimeType, sizeBytes, contentHash)
	if err != nil {
		return nil, err
	}
	return s.GetByID(ctx, id)
}

// querier is what a record is read and written through: one of the pools, or
// a transaction on the write pool (Intake.KeepPending).
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// insertMedia is the INSERT of CreateForPlugin, and returns the new id.
func insertMedia(ctx context.Context, q querier, websiteID int64, pluginID, filename, originalName, mimeType string, sizeBytes int64, contentHash string) (int64, error) {
	res, err := q.ExecContext(ctx,
		`INSERT INTO media (website_id, filename, original_name, mime_type, size_bytes, content_hash, owner_plugin)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		websiteID, filename, originalName, mimeType, sizeBytes, contentHash, pluginID)
	if err != nil {
		return 0, fmt.Errorf("create media: %w", err)
	}
	id, _ := res.LastInsertId()
	return id, nil
}

// UpdateMeta stores the description and caption of a file.
func (s *Store) UpdateMeta(ctx context.Context, id int64, altText, caption string) error {
	res, err := s.DB.Write.ExecContext(ctx,
		`UPDATE media SET alt_text = $1, caption = $2 WHERE id = $3`, altText, caption, id)
	if err != nil {
		return fmt.Errorf("update media meta: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// FindByHash returns an existing file with the same content, or nil.
//
// Uploading the same photo twice should say so rather than quietly filling the
// card with a second copy.
//
// Only the operator's own files are compared: a visitor's attachment stored
// for a plugin is that plugin's, and goes when its record is erased or
// expires, so an upload must never turn out to be it.
func (s *Store) FindByHash(ctx context.Context, websiteID int64, hash string) (*Media, error) {
	return s.FindByHashFor(ctx, websiteID, "", hash)
}

// FindByHashFor is FindByHash among the files stored for one plugin, "" for
// the operator's own. A file is never shared between owners: a plugin's
// attachment that matched the logo would otherwise be the logo, and the
// erasure of the attachment's record would take the logo with it.
func (s *Store) FindByHashFor(ctx context.Context, websiteID int64, pluginID, hash string) (*Media, error) {
	return findByHash(ctx, s.DB.Read, websiteID, pluginID, hash)
}

// findByHash is FindByHashFor through q.
func findByHash(ctx context.Context, q querier, websiteID int64, pluginID, hash string) (*Media, error) {
	if hash == "" {
		return nil, nil
	}
	m, err := scan(q.QueryRowContext(ctx,
		`SELECT `+projection("media")+` FROM media WHERE website_id = $1 AND content_hash = $2 AND owner_plugin = $3 LIMIT 1`,
		websiteID, hash, pluginID))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find media by hash: %w", err)
	}
	return m, nil
}

// CountMissingAltText reports how many images still have no description.
func (s *Store) CountMissingAltText(ctx context.Context, websiteID int64) (int, error) {
	var n int
	err := s.DB.Read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM media
		 WHERE website_id = $1 AND alt_text = '' AND mime_type LIKE 'image/%'`,
		websiteID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count missing alt text: %w", err)
	}
	return n, nil
}

// GetByID returns a media record by ID, or nil when it does not exist.
func (s *Store) GetByID(ctx context.Context, id int64) (*Media, error) {
	return getByID(ctx, s.DB.Read, id)
}

// getByID is GetByID through q.
func getByID(ctx context.Context, q querier, id int64) (*Media, error) {
	m, err := scan(q.QueryRowContext(ctx, `SELECT `+projection("media")+` FROM media WHERE id = $1`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get media by id: %w", err)
	}
	return m, nil
}

// GetByFilename returns a media record by website ID and filename.
func (s *Store) GetByFilename(ctx context.Context, websiteID int64, filename string) (*Media, error) {
	m, err := scan(s.DB.Read.QueryRowContext(ctx,
		`SELECT `+projection("media")+` FROM media WHERE website_id = $1 AND filename = $2`, websiteID, filename))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get media by filename: %w", err)
	}
	return m, nil
}

// ErrNotFound is returned when a media row does not exist.
var ErrNotFound = errors.New("media not found")

// DefaultPerPage is the media page size used when the caller passes none.
const DefaultPerPage = 24

// Filter narrows the media list.
type Filter struct {
	// Query matches the original file name and the description. LIKE is the
	// right answer at a few thousand rows per site; FTS5 would be machinery for
	// a list a person scrolls.
	Query string
	// MimePrefix is "image/" or "application/", or empty for everything.
	MimePrefix string
	// Unused restricts the list to files nothing of the website shows — the
	// view that actually reclaims space. "Shows" is InUse's definition, the
	// same statement, so the list never offers a file whose card says "In use".
	Unused bool
	// NoAlt restricts the list to images without a description — the ones
	// that are invisible to a screen reader and to a search engine.
	NoAlt bool
}

// List returns one page of media for a website, newest first, together with the
// total number of files.
//
// The grid renders a thumbnail per row, so an unpaginated list would make the
// page grow without bound as a site accumulates uploads.
func (s *Store) List(ctx context.Context, websiteID int64, f Filter, page, perPage int) ([]Media, int, error) {
	if perPage <= 0 {
		perPage = DefaultPerPage
	}
	if page <= 0 {
		page = 1
	}
	offset := (page - 1) * perPage

	where := ` WHERE m.website_id = $1`
	args := []any{websiteID}
	if q := strings.TrimSpace(f.Query); q != "" {
		args = append(args, "%"+q+"%")
		where += fmt.Sprintf(
			` AND (m.original_name LIKE $%d COLLATE NOCASE OR m.alt_text LIKE $%d COLLATE NOCASE)`,
			len(args), len(args))
	}
	if f.MimePrefix != "" {
		args = append(args, f.MimePrefix+"%")
		where += fmt.Sprintf(` AND m.mime_type LIKE $%d`, len(args))
	}
	with := ""
	if f.Unused {
		with = `WITH ` + usedCTEs(libraryIDs) + ` `
		where += ` AND m.id NOT IN (SELECT id FROM used)`
	}
	if f.NoAlt {
		where += ` AND m.alt_text = '' AND m.mime_type LIKE 'image/%'`
	}

	var total int
	if err := s.DB.Read.QueryRowContext(ctx,
		with+`SELECT COUNT(*) FROM media m`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count media: %w", err)
	}

	query := with + `SELECT ` + projection("m") + ` FROM media m` + where +
		fmt.Sprintf(` ORDER BY m.created_at DESC, m.id DESC LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	args = append(args, perPage, offset)

	rows, err := s.DB.Read.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list media: %w", err)
	}
	defer rows.Close()

	var items []Media
	for rows.Next() {
		m, err := scan(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan media: %w", err)
		}
		items = append(items, *m)
	}
	return items, total, rows.Err()
}

// prefixed qualifies the projection with a table alias.
func prefixed(alias string) string {
	parts := strings.Split(columns, ", ")
	for i, p := range parts {
		parts[i] = alias + "." + p
	}
	return strings.Join(parts, ", ")
}

// SaveCrop records an editor's choice and the size the picture now has.
//
// The dimensions travel with it because everything that lays out a page needs
// them — the width and height attributes that stop a page jumping while it
// loads, and the srcset that would otherwise offer a variant wider than the
// picture itself.
//
// The media type travels with it as well, in the same UPDATE: ApplyCrop may
// re-encode (a WebP source is written as PNG), so the type of the served file
// is what its bytes are, and the row must say that or the serve route announces
// one format over another. The caller passes the row's existing type when the
// crop did not change it.
func (s *Store) SaveCrop(ctx context.Context, id int64, c Crop, mimeType string, width, height int) error {
	c = c.Normalise()
	_, err := s.DB.Write.ExecContext(ctx,
		`UPDATE media SET crop_ratio = $1, crop_zoom = $2, crop_rotation = $3,
		 focus_x = $4, focus_y = $5, width = $6, height = $7, mime_type = $9,
		 -- The delivered file has become a different one, so it needs a
		 -- different address. Otherwise every browser that already has it goes
		 -- on showing the old picture.
		 version = version + 1
		 WHERE id = $8`,
		c.Ratio, c.Zoom, c.Rotation, c.FocusX, c.FocusY, width, height, id, mimeType)
	if err != nil {
		return fmt.Errorf("store crop: %w", err)
	}
	return nil
}

// SetMimeType gives a row the media type its file has, and raises the version.
//
// The version changes because the delivered bytes are announced differently
// now, so a copy a browser or a cache holds must be fetched again. A row that
// already has the type is not touched.
func (s *Store) SetMimeType(ctx context.Context, id int64, mimeType string) error {
	_, err := s.DB.Write.ExecContext(ctx,
		`UPDATE media SET mime_type = $1, version = version + 1
		 WHERE id = $2 AND mime_type <> $1`, mimeType, id)
	if err != nil {
		return fmt.Errorf("set media type: %w", err)
	}
	return nil
}

// SaveFocus records only where the subject is.
//
// Separate from SaveCrop because it is a separate act: moving the focus point
// changes how a theme frames a picture it has to squeeze into a fixed shape,
// and that needs no re-encoding at all.
func (s *Store) SaveFocus(ctx context.Context, id, x, y int64) error {
	_, err := s.DB.Write.ExecContext(ctx,
		`UPDATE media SET focus_x = $1, focus_y = $2 WHERE id = $3`,
		clampPercent(int(x)), clampPercent(int(y)), id)
	if err != nil {
		return fmt.Errorf("store focus: %w", err)
	}
	return nil
}

// LibraryCounts are the numbers beside the collections of the media library.
type LibraryCounts struct {
	All, Images, Videos, Documents, Unused, NoAlt int
}

// Counts reports how many files of one website fall into each collection, in
// one statement. Unused is counted with InUse's definition, as the filter is.
func (s *Store) Counts(ctx context.Context, websiteID int64) (LibraryCounts, error) {
	var c LibraryCounts
	err := s.DB.Read.QueryRowContext(ctx,
		`WITH `+usedCTEs(libraryIDs)+`
		 SELECT COUNT(*),
		        COALESCE(SUM(m.mime_type LIKE 'image/%'), 0),
		        COALESCE(SUM(m.mime_type LIKE 'video/%'), 0),
		        COALESCE(SUM(m.mime_type LIKE 'application/%'), 0),
		        COALESCE(SUM(m.id NOT IN (SELECT id FROM used)), 0),
		        COALESCE(SUM(m.alt_text = '' AND m.mime_type LIKE 'image/%'), 0)
		   FROM media m WHERE m.website_id = $1`,
		websiteID).Scan(&c.All, &c.Images, &c.Videos, &c.Documents, &c.Unused, &c.NoAlt)
	if err != nil {
		return c, fmt.Errorf("count library: %w", err)
	}
	return c, nil
}
