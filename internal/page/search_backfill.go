// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package page

import (
	"context"
	"fmt"
)

// defaultSearchBatch is the batch size a caller that names none gets. Measured
// on five thousand pages of about two kilobytes: 917 ms in total.
const defaultSearchBatch = 200

// searchRow is one page waiting for its search text.
type searchRow struct {
	id       int64
	markdown string
	html     string
}

// BackfillSearch gives every page saved before the visible-text index its
// search text, taken from the rendered HTML, and returns how many it rewrote.
//
// A page is waiting while its search_rev is below SearchRev. Migration 00071
// leaves every page at zero, with the source in search_text so that search
// goes on working in the meantime; each rewrite here, and each ordinary save,
// moves a page to SearchRev. Raising SearchRev after a change to VisibleText
// therefore reruns the whole job.
//
// A job and not a migration or a step of opening the database: this
// repository has no migrations written in Go, and a blocking step would make
// the first requests wait on the biggest site for as long as it takes. The
// work is cut into batches so that the single write connection is held for one
// transaction at a time and an editor's save slots in between. The write is
// guarded by search_rev, so a save that races a batch has already moved its
// page and is left alone.
func (s *Store) BackfillSearch(ctx context.Context, batch int) (int, error) {
	if batch < 1 {
		batch = defaultSearchBatch
	}
	total := 0
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		rows, err := s.readSearchBatch(ctx, batch)
		if err != nil {
			return total, err
		}
		n, err := s.writeSearchBatch(ctx, rows)
		total += n
		if err != nil {
			return total, err
		}
		if len(rows) < batch {
			return total, nil
		}
	}
}

// readSearchBatch reads the next pages that are waiting and closes the cursor
// before it returns, so nothing holds a read open across the write that
// follows. Trashed pages are included: they are in the index too.
func (s *Store) readSearchBatch(ctx context.Context, limit int) ([]searchRow, error) {
	cur, err := s.DB.Read.QueryContext(ctx,
		`SELECT id, content_markdown, content_html FROM pages
		  WHERE search_rev < $1 ORDER BY id LIMIT $2`, SearchRev, limit)
	if err != nil {
		return nil, fmt.Errorf("list pages without search text: %w", err)
	}
	defer cur.Close()
	var rows []searchRow
	for cur.Next() {
		var r searchRow
		if err := cur.Scan(&r.id, &r.markdown, &r.html); err != nil {
			return nil, fmt.Errorf("scan page: %w", err)
		}
		rows = append(rows, r)
	}
	if err := cur.Err(); err != nil {
		return nil, err
	}
	return rows, nil
}

// writeSearchBatch writes one batch in one transaction and returns how many
// rows it changed. It touches neither version nor updated_at: this is not an
// edit. The search_rev condition is what lets a save that came in after the
// batch was read win.
func (s *Store) writeSearchBatch(ctx context.Context, rows []searchRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	tx, err := s.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback()
	n := 0
	for _, r := range rows {
		res, err := tx.ExecContext(ctx,
			`UPDATE pages SET search_text = $1, search_rev = $2 WHERE id = $3 AND search_rev < $2`,
			searchText(r.markdown, r.html), SearchRev, r.id)
		if err != nil {
			return 0, fmt.Errorf("write search text of page %d: %w", r.id, err)
		}
		if c, _ := res.RowsAffected(); c > 0 {
			n++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return n, nil
}
