package stand

import (
	"context"
	"database/sql"
	"encoding/json"
)

// Limit changes one limit of somebody, on both kinds of databases.
func Limit(ctx context.Context, db *sql.DB, user int64, name string, n int) error {
	var raw string
	if err := db.QueryRowContext(ctx, `SELECT limits FROM users WHERE id = ?`, user).Scan(&raw); err != nil {
		return err
	}
	all := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &all); err != nil {
		return err
	}
	all[name] = n
	out, err := json.Marshal(all)
	if err == nil {
		_, err = db.ExecContext(ctx, `UPDATE users SET limits = ? WHERE id = ?`, string(out), user)
	}
	return err
}
