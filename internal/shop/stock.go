// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"database/sql"
	"fmt"
)

// The goods of an order, in one place. An order holds the pieces it took
// (orders.stock_held), each line says how many they were
// (order_items.stock_taken), and only the functions here move them.
//
// All of them run on the caller's write transaction. It begins immediately on
// the only write connection, so what is read here cannot be overtaken before
// the write that follows it.

// reserveStock takes pieces of one article, and reports false when there are
// not enough of them or the article tracks no stock. A conditional UPDATE
// rather than a read followed by a write, so the stock never goes below zero.
func reserveStock(ctx context.Context, tx *sql.Tx, productID int64, quantity int) (bool, error) {
	res, err := tx.ExecContext(ctx,
		`UPDATE products SET stock = stock - $1
		 WHERE id = $2 AND stock IS NOT NULL AND stock >= $1`,
		quantity, productID)
	if err != nil {
		return false, fmt.Errorf("reserve stock: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("reserve stock: %w", err)
	}
	return n == 1, nil
}

// returnStock puts what an order took back into stock. An order that holds
// nothing is left alone, which is what makes a second return impossible.
func returnStock(ctx context.Context, tx *sql.Tx, orderID int64) error {
	res, err := tx.ExecContext(ctx,
		`UPDATE orders SET stock_held = 0 WHERE id = $1 AND stock_held = 1`, orderID)
	if err != nil {
		return fmt.Errorf("return stock: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	// An article that is gone or no longer tracked gets nothing back, and its
	// line has nothing to take again.
	if _, err := tx.ExecContext(ctx,
		`UPDATE order_items SET stock_taken = 0
		 WHERE order_id = $1 AND NOT EXISTS (
		     SELECT 1 FROM products p WHERE p.id = order_items.product_id AND p.stock IS NOT NULL)`,
		orderID); err != nil {
		return fmt.Errorf("return stock: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE products SET stock = stock + (
		     SELECT SUM(stock_taken) FROM order_items
		      WHERE order_id = $1 AND product_id = products.id)
		 WHERE stock IS NOT NULL AND id IN (
		     SELECT product_id FROM order_items WHERE order_id = $1 AND stock_taken > 0)`,
		orderID); err != nil {
		return fmt.Errorf("return stock: %w", err)
	}
	return nil
}

// takeStock reserves the goods of an order again after they went back. An order
// that holds them already is left alone.
//
// When one article has too little it answers ErrOutOfStock before anything is
// written, so the caller may go on using the transaction.
func takeStock(ctx context.Context, tx *sql.Tx, orderID int64) error {
	var held bool
	if err := tx.QueryRowContext(ctx,
		`SELECT stock_held FROM orders WHERE id = $1`, orderID).Scan(&held); err != nil {
		return fmt.Errorf("take stock: %w", err)
	}
	if held {
		return nil
	}

	lines, err := takenLines(ctx, tx, orderID)
	if err != nil {
		return fmt.Errorf("take stock: %w", err)
	}
	// Added up per article, in case two lines name the same one.
	need := map[int64]int{}
	for _, l := range lines {
		if !l.stock.Valid {
			continue
		}
		need[l.productID.Int64] += l.quantity
		if int64(need[l.productID.Int64]) > l.stock.Int64 {
			return ErrOutOfStock{Title: l.title}
		}
	}

	for _, l := range lines {
		if !l.stock.Valid {
			if _, err := tx.ExecContext(ctx,
				`UPDATE order_items SET stock_taken = 0 WHERE id = $1`, l.id); err != nil {
				return fmt.Errorf("take stock: %w", err)
			}
			continue
		}
		ok, err := reserveStock(ctx, tx, l.productID.Int64, l.quantity)
		if err != nil {
			return err
		}
		if !ok {
			// Not ErrOutOfStock: something is written already, so the whole
			// transaction has to go.
			return fmt.Errorf("take stock: %q changed inside the transaction", l.title)
		}
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE orders SET stock_held = 1 WHERE id = $1`, orderID); err != nil {
		return fmt.Errorf("take stock: %w", err)
	}
	return nil
}

// takenLine is a line that took pieces, with what its article has today. stock
// is not valid for an article that is gone or no longer tracked.
type takenLine struct {
	id        int64
	title     string
	quantity  int
	productID sql.NullInt64
	stock     sql.NullInt64
}

func takenLines(ctx context.Context, tx *sql.Tx, orderID int64) ([]takenLine, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT i.id, i.title, i.stock_taken, p.id, p.stock
		 FROM order_items i LEFT JOIN products p ON p.id = i.product_id
		 WHERE i.order_id = $1 AND i.stock_taken > 0
		 ORDER BY i.position, i.id`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []takenLine
	for rows.Next() {
		var l takenLine
		if err := rows.Scan(&l.id, &l.title, &l.quantity, &l.productID, &l.stock); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
