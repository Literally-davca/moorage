package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Plugin is an uploaded WASM module; the code itself is read separately.
type Plugin struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	SHA256    string    `json:"sha256"`
	Size      int       `json:"size"`
	Allow     []string  `json:"allow"` // addresses the module may call
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
	CreatedBy string    `json:"createdBy"`
}

const pluginCols = `id, name, sha256, length(wasm), allow, enabled, created_at, created_by`

func scanPlugin(scan func(...any) error, extra ...any) (Plugin, error) {
	var p Plugin
	var allow string
	var enabled int
	var created int64
	err := scan(append([]any{&p.ID, &p.Name, &p.SHA256, &p.Size, &allow, &enabled, &created, &p.CreatedBy}, extra...)...)
	p.Enabled, p.CreatedAt = enabled == 1, time.Unix(created, 0)
	p.Allow = []string{}
	json.Unmarshal([]byte(allow), &p.Allow) //nolint:errcheck // written by SavePlugin
	return p, err
}

func (s *Store) Plugins(ctx context.Context) ([]Plugin, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+pluginCols+` FROM plugins ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Plugin{}
	for rows.Next() {
		p, err := scanPlugin(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PluginCode returns a plugin and its module.
func (s *Store) PluginCode(ctx context.Context, name string) (Plugin, []byte, error) {
	var wasm []byte
	p, err := scanPlugin(s.db.QueryRowContext(ctx, `SELECT `+pluginCols+`, wasm FROM plugins WHERE name = ?`, name).Scan, &wasm)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return p, wasm, err
}

// SavePlugin stores a module under its name. New code is always disabled.
func (s *Store) SavePlugin(ctx context.Context, name, sha string, wasm []byte, allow []string, by string) error {
	b, _ := json.Marshal(allow)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO plugins (name, sha256, wasm, allow, enabled, created_at, created_by) VALUES (?, ?, ?, ?, 0, ?, ?)
		ON CONFLICT(name) DO UPDATE SET sha256 = excluded.sha256, wasm = excluded.wasm, allow = excluded.allow,
			enabled = 0, created_at = excluded.created_at, created_by = excluded.created_by`,
		name, sha, wasm, string(b), time.Now().Unix(), by)
	return err
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetPlugin(ctx context.Context, name string, enabled bool, allow []string) error {
	b, _ := json.Marshal(allow)
	return affected(s.db.ExecContext(ctx, `UPDATE plugins SET enabled = ?, allow = ? WHERE name = ?`, enabled, string(b), name))
}

func (s *Store) DeletePlugin(ctx context.Context, name string) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM plugins WHERE name = ?`, name))
}
