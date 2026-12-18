-- SPDX-FileCopyrightText: 2026 holzcloud.ch
-- SPDX-License-Identifier: AGPL-3.0-only

-- +goose Up

-- The search index holds the text a visitor can see.
--
-- Until now pages_fts indexed content_markdown, which is the author's source:
-- an HTML comment, a script or style body and the value of a link's title
-- attribute were search hits, and showed up in the snippet. The index is an
-- external-content FTS5 table, which can only index a column of the table it
-- stands for, and an FTS5 table cannot rename a column. So the text gets a
-- column of its own on pages, and the index and its three triggers are
-- recreated over it.
--
-- search_text is written by the page store from the rendered HTML on every
-- save. search_rev says which version of the extraction rules wrote it; a row
-- below the current one is waiting for the search-backfill job, which rewrites
-- it. Raising the number later reruns the job for every page.

ALTER TABLE pages ADD COLUMN search_text TEXT NOT NULL DEFAULT '';
ALTER TABLE pages ADD COLUMN search_rev INTEGER NOT NULL DEFAULT 0;

DROP TRIGGER IF EXISTS pages_fts_update;
DROP TRIGGER IF EXISTS pages_fts_delete;
DROP TRIGGER IF EXISTS pages_fts_insert;
DROP TABLE IF EXISTS pages_fts;

-- Transitional: until the backfill has run, a page is found by its source, as
-- before. It also makes the first 'delete' a trigger sends carry exactly the
-- text that was indexed; an external-content index is corrupted by a 'delete'
-- with text it never held.
UPDATE pages SET search_text = content_markdown;

-- +goose StatementBegin
CREATE VIRTUAL TABLE pages_fts USING fts5(
    title,
    search_text,
    content='pages',
    content_rowid='id',
    tokenize="unicode61 remove_diacritics 2"
);
-- +goose StatementEnd

INSERT INTO pages_fts(pages_fts) VALUES('rebuild');

-- +goose StatementBegin
CREATE TRIGGER pages_fts_insert AFTER INSERT ON pages BEGIN
    INSERT INTO pages_fts(rowid, title, search_text)
    VALUES (new.id, new.title, new.search_text);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER pages_fts_delete AFTER DELETE ON pages BEGIN
    INSERT INTO pages_fts(pages_fts, rowid, title, search_text)
    VALUES ('delete', old.id, old.title, old.search_text);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER pages_fts_update AFTER UPDATE ON pages BEGIN
    INSERT INTO pages_fts(pages_fts, rowid, title, search_text)
    VALUES ('delete', old.id, old.title, old.search_text);
    INSERT INTO pages_fts(rowid, title, search_text)
    VALUES (new.id, new.title, new.search_text);
END;
-- +goose StatementEnd

-- +goose Down

DROP TRIGGER IF EXISTS pages_fts_update;
DROP TRIGGER IF EXISTS pages_fts_delete;
DROP TRIGGER IF EXISTS pages_fts_insert;
DROP TABLE IF EXISTS pages_fts;

ALTER TABLE pages DROP COLUMN search_rev;
ALTER TABLE pages DROP COLUMN search_text;

-- +goose StatementBegin
CREATE VIRTUAL TABLE pages_fts USING fts5(
    title,
    content_markdown,
    content='pages',
    content_rowid='id',
    tokenize="unicode61 remove_diacritics 2"
);
-- +goose StatementEnd

INSERT INTO pages_fts(pages_fts) VALUES('rebuild');

-- +goose StatementBegin
CREATE TRIGGER pages_fts_insert AFTER INSERT ON pages BEGIN
    INSERT INTO pages_fts(rowid, title, content_markdown)
    VALUES (new.id, new.title, new.content_markdown);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER pages_fts_delete AFTER DELETE ON pages BEGIN
    INSERT INTO pages_fts(pages_fts, rowid, title, content_markdown)
    VALUES ('delete', old.id, old.title, old.content_markdown);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER pages_fts_update AFTER UPDATE ON pages BEGIN
    INSERT INTO pages_fts(pages_fts, rowid, title, content_markdown)
    VALUES ('delete', old.id, old.title, old.content_markdown);
    INSERT INTO pages_fts(rowid, title, content_markdown)
    VALUES (new.id, new.title, new.content_markdown);
END;
-- +goose StatementEnd
