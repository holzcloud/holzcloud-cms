// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

// Package term stores the free-form labels that group content across menus.
//
// Labels stay in the core, unlike the search or the contact form. They look
// optional and are not: a label is part of how a page is written, not a feature
// beside it. The field sits in the editor, the values reach every theme through
// Page.Terms and Site.Terms, the archive groups by them, and the export carries
// them. A plugin can reach none of those four places, so moving labels out
// would mean assigning them on a separate screen and showing them nowhere —
// worse than what exists, in exchange for a line in a manifest.
package term

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/page"
)

// Term is one label.
type Term struct {
	ID   int64
	Slug string
	Name string
	// Count is how many published items carry the label. It is only filled by
	// the listing queries that ask for it.
	Count int
}

// URL is the label's public archive address.
func (t Term) URL() string { return "/tag/" + t.Slug }

// Store handles SQL operations for terms.
type Store struct {
	DB *db.DB
}

// NewStore creates a new term store.
func NewStore(database *db.DB) *Store { return &Store{DB: database} }

// MaxPerPage bounds how many labels one item may carry.
//
// Not a database constraint but an editorial one: thirty labels on one entry
// describe nothing, and the field is the kind that invites them.
const MaxPerPage = 12

// MaxNameLength bounds a single label.
const MaxNameLength = 60

// Normalize folds one label name into the spelling that is stored, and returns
// "" for one that cannot become a label at all.
//
// The half of Parse that is about a single name: runs of whitespace become one
// space, an over-long name is cut to MaxNameLength, and a name that slugifies
// to nothing is dropped — the last is the guard Parse has always carried and
// does not fire today, because page.Slugify falls back to a placeholder rather
// than returning "". What it deliberately does not do is split on commas
// or count towards MaxPerPage. Both of those belong to the field an editor
// types into — a list of labels for one entry — and to nothing else. A name
// that already stands on its own, out of an archive's manifest or a column of
// an imported file, has to reach this and not Parse: Parse would tear a name
// with a comma in it in two and would stop at the twelfth.
func Normalize(raw string) string {
	name := strings.Join(strings.Fields(raw), " ")
	if name == "" {
		return ""
	}
	if len([]rune(name)) > MaxNameLength {
		name = string([]rune(name)[:MaxNameLength])
	}
	if page.Slugify(name) == "" {
		return ""
	}
	return name
}

// Parse reads the comma-separated field an editor types.
//
// Duplicates that differ only in case or spacing are folded together — "Möbel" //nolint:german — the example labels
// and "möbel" are one label, and storing both would split an archive in two //nolint:german — the example labels
// with no visible reason.
func Parse(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		name := Normalize(part)
		if name == "" {
			continue
		}
		slug := page.Slugify(name)
		if seen[slug] {
			continue
		}
		seen[slug] = true
		out = append(out, name)
		if len(out) == MaxPerPage {
			break
		}
	}
	return out
}

// Format renders a page's labels back into the editor's field.
func Format(terms []Term) string {
	names := make([]string, len(terms))
	for i, t := range terms {
		names[i] = t.Name
	}
	return strings.Join(names, ", ")
}

// SetForPage replaces the labels of one item.
//
// Everything happens in one transaction: a half-applied change would leave the
// entry showing labels it no longer has and missing ones it does.
func (s *Store) SetForPage(ctx context.Context, websiteID, pageID int64, names []string) error {
	tx, err := s.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin set terms: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM page_terms WHERE page_id = $1`, pageID); err != nil {
		return fmt.Errorf("clear terms: %w", err)
	}

	for _, name := range names {
		slug := page.Slugify(name)
		if slug == "" {
			continue
		}
		// The label may already exist under a different spelling of the same
		// slug; the existing name wins, so an archive does not rename itself
		// because someone typed it in lower case once.
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO terms (website_id, slug, name) VALUES ($1, $2, $3)
			 ON CONFLICT (website_id, slug) DO NOTHING`, websiteID, slug, name); err != nil {
			return fmt.Errorf("create term %q: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO page_terms (page_id, term_id)
			 SELECT $1, id FROM terms WHERE website_id = $2 AND slug = $3`,
			pageID, websiteID, slug); err != nil {
			return fmt.Errorf("attach term %q: %w", name, err)
		}
	}
	return tx.Commit()
}

// ForPage returns the labels of one item, alphabetically.
func (s *Store) ForPage(ctx context.Context, pageID int64) ([]Term, error) {
	rows, err := s.DB.Read.QueryContext(ctx,
		`SELECT t.id, t.slug, t.name FROM terms t
		 JOIN page_terms pt ON pt.term_id = t.id
		 WHERE pt.page_id = $1 ORDER BY t.name COLLATE NOCASE`, pageID)
	if err != nil {
		return nil, fmt.Errorf("list terms for page: %w", err)
	}
	defer rows.Close()

	var terms []Term
	for rows.Next() {
		var t Term
		if err := rows.Scan(&t.ID, &t.Slug, &t.Name); err != nil {
			return nil, fmt.Errorf("scan term: %w", err)
		}
		terms = append(terms, t)
	}
	return terms, rows.Err()
}

// ForPages returns the labels of several items at once, keyed by page id.
//
// One query rather than one per row: an archive of ten entries would otherwise
// cost eleven round trips to show its labels.
func (s *Store) ForPages(ctx context.Context, ids []int64) (map[int64][]Term, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
		placeholders[i] = "$" + strconv.Itoa(i+1)
	}

	rows, err := s.DB.Read.QueryContext(ctx,
		`SELECT pt.page_id, t.id, t.slug, t.name FROM terms t
		 JOIN page_terms pt ON pt.term_id = t.id
		 WHERE pt.page_id IN (`+strings.Join(placeholders, ", ")+`)
		 ORDER BY t.name COLLATE NOCASE`, args...)
	if err != nil {
		return nil, fmt.Errorf("list terms for pages: %w", err)
	}
	defer rows.Close()

	out := map[int64][]Term{}
	for rows.Next() {
		var pageID int64
		var t Term
		if err := rows.Scan(&pageID, &t.ID, &t.Slug, &t.Name); err != nil {
			return nil, fmt.Errorf("scan term: %w", err)
		}
		out[pageID] = append(out[pageID], t)
	}
	return out, rows.Err()
}

// GetBySlug returns one label of a website, or nil.
func (s *Store) GetBySlug(ctx context.Context, websiteID int64, slug string) (*Term, error) {
	var t Term
	err := s.DB.Read.QueryRowContext(ctx,
		`SELECT id, slug, name FROM terms WHERE website_id = $1 AND slug = $2`,
		websiteID, slug).Scan(&t.ID, &t.Slug, &t.Name)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get term: %w", err)
	}
	return &t, nil
}

// ListWithCounts returns the labels that have at least one publicly visible
// item, with how many.
//
// A label whose only entry is a draft must not appear: it would lead a visitor
// to an empty archive, and it would leak the fact that the draft exists.
func (s *Store) ListWithCounts(ctx context.Context, websiteID int64) ([]Term, error) {
	rows, err := s.DB.Read.QueryContext(ctx,
		`SELECT t.id, t.slug, t.name, COUNT(p.id) AS n
		 FROM terms t
		 JOIN page_terms pt ON pt.term_id = t.id
		 JOIN pages p ON p.id = pt.page_id
		 WHERE t.website_id = $1`+page.ListablePredicateFor("p")+`
		 GROUP BY t.id ORDER BY n DESC, t.name COLLATE NOCASE`, websiteID)
	if err != nil {
		return nil, fmt.Errorf("list terms: %w", err)
	}
	defer rows.Close()

	var terms []Term
	for rows.Next() {
		var t Term
		if err := rows.Scan(&t.ID, &t.Slug, &t.Name, &t.Count); err != nil {
			return nil, fmt.Errorf("scan term: %w", err)
		}
		terms = append(terms, t)
	}
	return terms, rows.Err()
}

// ListAll returns every label of a website with its total usage, including
// labels only draft content carries — this is the admin's view.
func (s *Store) ListAll(ctx context.Context, websiteID int64) ([]Term, error) {
	rows, err := s.DB.Read.QueryContext(ctx,
		`SELECT t.id, t.slug, t.name,
		        (SELECT COUNT(*) FROM page_terms pt
		         JOIN pages p ON p.id = pt.page_id
		         WHERE pt.term_id = t.id AND p.deleted_at IS NULL) AS n
		 FROM terms t WHERE t.website_id = $1
		 ORDER BY t.name COLLATE NOCASE`, websiteID)
	if err != nil {
		return nil, fmt.Errorf("list all terms: %w", err)
	}
	defer rows.Close()

	var terms []Term
	for rows.Next() {
		var t Term
		if err := rows.Scan(&t.ID, &t.Slug, &t.Name, &t.Count); err != nil {
			return nil, fmt.Errorf("scan term: %w", err)
		}
		terms = append(terms, t)
	}
	return terms, rows.Err()
}

// Exists reports whether id is a label of this website. The scope check a
// handler asks before anything else, so another website's label answers 404.
func (s *Store) Exists(ctx context.Context, websiteID, id int64) (bool, error) {
	var found bool
	err := s.DB.Read.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM terms WHERE id = $1 AND website_id = $2)`, id, websiteID).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("term exists: %w", err)
	}
	return found, nil
}

// Delete removes a label. The rows in page_terms go with it through the
// cascade; the content itself is untouched.
func (s *Store) Delete(ctx context.Context, websiteID, id int64) error {
	_, err := s.DB.Write.ExecContext(ctx,
		`DELETE FROM terms WHERE id = $1 AND website_id = $2`, id, websiteID)
	if err != nil {
		return fmt.Errorf("delete term: %w", err)
	}
	return nil
}

// Rename changes the visible name of a label without moving its address.
//
// The slug stays: it is what links and search results point at, and renaming
// "Möbel" to "Möbelbau" should not break every link that already exists. //nolint:german — the example labels
func (s *Store) Rename(ctx context.Context, websiteID, id int64, name string) error {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return fmt.Errorf("a label needs a name")
	}
	res, err := s.DB.Write.ExecContext(ctx,
		`UPDATE terms SET name = $1 WHERE id = $2 AND website_id = $3`, name, id, websiteID)
	if err != nil {
		return fmt.Errorf("rename term: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("term %d not found", id)
	}
	return nil
}

// EnsureNames creates the labels a set of names describes, without attaching
// them to anything. It returns how many names produced a usable slug.
//
// The label-creating half of SetForPage and nothing else. A near-copy rather
// than a shared helper, for the same reason SetForProduct is one: the two
// differ in what they do afterwards, and hiding that behind a parameter would
// turn two readable statements into one that has to be trusted.
//
// The one thing that must not drift: the slug is derived with page.Slugify,
// the same call SetForPage makes. A label created by one function and looked
// for by the other has to be the same row — if the two derivations ever
// disagreed, an import would create a second label beside the one it meant to
// reuse, and both would look right in every listing.
//
// An existing label keeps the name it already has, which is what the ON
// CONFLICT does: an import must not rename an archive that is already there.
func (s *Store) EnsureNames(ctx context.Context, websiteID int64, names []string) (int, error) {
	tx, err := s.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin ensure terms: %w", err)
	}
	defer tx.Rollback()

	n := 0
	for _, name := range names {
		slug := page.Slugify(name)
		if slug == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO terms (website_id, slug, name) VALUES ($1, $2, $3)
			 ON CONFLICT (website_id, slug) DO NOTHING`, websiteID, slug, name); err != nil {
			return 0, fmt.Errorf("create term %q: %w", name, err)
		}
		n++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

// SetForProduct replaces a product's categories, creating labels that do not
// exist yet.
//
// A near-copy of SetForPage rather than a shared helper: the two differ only in
// the join table, and the alternative — passing a table name into a query
// builder — turns two readable statements into one that has to be trusted. The
// behaviour that matters is identical and deliberate: a label that already
// exists keeps its spelling, so a shop category does not rename itself because
// someone typed it in lower case once.
//
// Where the two no longer read alike is the scoping, and that is on purpose.
// Both statements here require the product to belong to websiteID before they
// touch it, because a caller that had the wrong product id did reach this
// function: the product save handler passed the address's website together
// with a foreign product, the unscoped DELETE cleared that product's labels
// and the INSERT attached one of the caller's own — a row in product_terms
// spanning two websites. The handler is fixed and the store now refuses as
// well, so the same mistake cannot be made twice. SetForPage has the same
// unscoped shape and its five callers all create the page they then label, so
// it has not been touched; if that ever stops being true it needs this
// treatment too.
func (s *Store) SetForProduct(ctx context.Context, websiteID, productID int64, names []string) error {
	tx, err := s.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin set product terms: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM product_terms
		 WHERE product_id IN (SELECT id FROM products WHERE id = $1 AND website_id = $2)`,
		productID, websiteID); err != nil {
		return fmt.Errorf("clear product terms: %w", err)
	}

	for _, name := range names {
		slug := page.Slugify(name)
		if slug == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO terms (website_id, slug, name) VALUES ($1, $2, $3)
			 ON CONFLICT (website_id, slug) DO NOTHING`, websiteID, slug, name); err != nil {
			return fmt.Errorf("create term %q: %w", name, err)
		}
		// The join on the website is what keeps the two sides of this row on
		// the same site: no product from elsewhere, no label from elsewhere.
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO product_terms (product_id, term_id)
			 SELECT p.id, t.id FROM products p
			 JOIN terms t ON t.website_id = p.website_id
			 WHERE p.id = $1 AND p.website_id = $2 AND t.slug = $3`,
			productID, websiteID, slug); err != nil {
			return fmt.Errorf("attach term %q: %w", name, err)
		}
	}
	return tx.Commit()
}
