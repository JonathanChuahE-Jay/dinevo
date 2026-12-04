package inventory

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// DeductForLine books 'sale' movements for every recipe ingredient of the item.
// Idempotent per (line, ingredient) thanks to the unique index.
func DeductForLine(ctx context.Context, tx pgx.Tx, merchantID, branchID, lineID, itemID uuid.UUID, qty int, by *uuid.UUID) error {
	rows, err := tx.Query(ctx, `SELECT ingredient_id, qty FROM recipes WHERE item_id=$1`, itemID)
	if err != nil {
		return err
	}
	type rl struct {
		ing uuid.UUID
		q   float64
	}
	var rs []rl
	for rows.Next() {
		var x rl
		if err := rows.Scan(&x.ing, &x.q); err != nil {
			rows.Close()
			return err
		}
		rs = append(rs, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, x := range rs {
		delta := -x.q * float64(qty)
		tag, err := tx.Exec(ctx, `INSERT INTO stock_movements(merchant_id,branch_id,ingredient_id,movement_type,qty_delta,order_line_id,created_by)
			VALUES($1,$2,$3,'sale',$4,$5,$6) ON CONFLICT DO NOTHING`, merchantID, branchID, x.ing, delta, lineID, by)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		if err := bump(ctx, tx, merchantID, branchID, x.ing, delta); err != nil {
			return err
		}
	}
	return nil
}

// ReverseForLine returns stock for a line that was cancelled/voided. Only
// reverses movements that exist and have not been reversed yet.
func ReverseForLine(ctx context.Context, tx pgx.Tx, merchantID, lineID uuid.UUID, by *uuid.UUID) error {
	rows, err := tx.Query(ctx, `SELECT s.branch_id, s.ingredient_id, s.qty_delta FROM stock_movements s
		WHERE s.order_line_id=$1 AND s.movement_type='sale'
		  AND NOT EXISTS (SELECT 1 FROM stock_movements r WHERE r.order_line_id=s.order_line_id AND r.ingredient_id=s.ingredient_id AND r.movement_type='sale_reversal')`, lineID)
	if err != nil {
		return err
	}
	type mv struct {
		b, i uuid.UUID
		d    float64
	}
	var ms []mv
	for rows.Next() {
		var m mv
		if err := rows.Scan(&m.b, &m.i, &m.d); err != nil {
			rows.Close()
			return err
		}
		ms = append(ms, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, m := range ms {
		tag, err := tx.Exec(ctx, `INSERT INTO stock_movements(merchant_id,branch_id,ingredient_id,movement_type,qty_delta,order_line_id,created_by)
			VALUES($1,$2,$3,'sale_reversal',$4,$5,$6) ON CONFLICT DO NOTHING`, merchantID, m.b, m.i, -m.d, lineID, by)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			if err := bump(ctx, tx, merchantID, m.b, m.i, -m.d); err != nil {
				return err
			}
		}
	}
	return nil
}

func bump(ctx context.Context, tx pgx.Tx, merchantID, branchID, ingredientID uuid.UUID, delta float64) error {
	_, err := tx.Exec(ctx, `INSERT INTO stock_levels(merchant_id,branch_id,ingredient_id,qty) VALUES($1,$2,$3,$4)
		ON CONFLICT (branch_id,ingredient_id) DO UPDATE SET qty = stock_levels.qty + EXCLUDED.qty`, merchantID, branchID, ingredientID, delta)
	return err
}
