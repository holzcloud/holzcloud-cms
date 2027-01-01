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

-- Orders written before. An order that is not cancelled holds its goods, as far
-- as the article has a stock today. A cancelled order holds nothing: its stock
-- may have been corrected by hand, and giving it back again would count the
-- same pieces twice.
UPDATE orders SET stock_held = 1 WHERE status <> 'cancelled';

UPDATE order_items SET stock_taken = quantity
 WHERE order_id IN (SELECT id FROM orders WHERE status <> 'cancelled')
   AND product_id IN (SELECT id FROM products WHERE stock IS NOT NULL);

-- +goose Down

ALTER TABLE order_items DROP COLUMN stock_taken;
ALTER TABLE orders DROP COLUMN expired_at;
ALTER TABLE orders DROP COLUMN stock_held;
