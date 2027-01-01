-- SPDX-FileCopyrightText: 2026 holzcloud.ch
-- SPDX-License-Identifier: AGPL-3.0-only

-- +goose Up

-- What an order took from the stock, so that cancelling it or a failed payment
-- gives exactly that back, and only once.
ALTER TABLE orders ADD COLUMN stock_held INTEGER NOT NULL DEFAULT 0 CHECK (stock_held IN (0, 1));

-- Set when an unpaid online order was cancelled by the job, not by a person.
-- Money that arrives later brings such an order back.
ALTER TABLE orders ADD COLUMN expired_at TEXT;

-- The pieces a line took: 0 for an article whose stock was not tracked.
ALTER TABLE order_items ADD COLUMN stock_taken INTEGER NOT NULL DEFAULT 0 CHECK (stock_taken >= 0);

-- Set for every order written from now on. An order written before has no record
-- of what it took: it holds nothing to give back, because its articles may have
-- been untracked then or corrected by hand since, and it is never cancelled for
-- want of payment, because its money may have arrived without the order saying so.
ALTER TABLE orders ADD COLUMN stock_recorded INTEGER NOT NULL DEFAULT 0 CHECK (stock_recorded IN (0, 1));

-- +goose Down

ALTER TABLE order_items DROP COLUMN stock_taken;
ALTER TABLE orders DROP COLUMN stock_recorded;
ALTER TABLE orders DROP COLUMN expired_at;
ALTER TABLE orders DROP COLUMN stock_held;
