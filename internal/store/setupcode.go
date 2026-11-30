package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// SetStackTemplate records which template a stack was created from, so template-defined
// first-run setup rules can be matched later.
func (s *Store) SetStackTemplate(ctx context.Context, hostID, stack, source, templateID string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO stack_templates (host_id, stack, source, template_id)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT (host_id, stack) DO UPDATE SET source = excluded.source, template_id = excluded.template_id`,
		hostID, stack, source, templateID)
	return err
}

// StackTemplateOf returns the template source and ID recorded when stack was created.
func (s *Store) StackTemplateOf(ctx context.Context, hostID, stack string) (source, templateID string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT source, template_id FROM stack_templates WHERE host_id = ? AND stack = ?`,
		hostID, stack).Scan(&source, &templateID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return source, templateID, true, nil
}

// IsSetupDone reports whether an admin dismissed the first-run setup card for this stack+imageKey.
func (s *Store) IsSetupDone(ctx context.Context, hostID, stack, imageKey string) (bool, error) {
	var v int
	err := s.db.QueryRowContext(ctx,
		`SELECT 1 FROM stack_setup_done WHERE host_id = ? AND stack = ? AND image_key = ?`,
		hostID, stack, imageKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// MarkSetupDone marks the first-run setup card dismissed for this stack+imageKey.
func (s *Store) MarkSetupDone(ctx context.Context, hostID, stack, imageKey string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO stack_setup_done (host_id, stack, image_key, done_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT (host_id, stack, image_key) DO UPDATE SET done_at = excluded.done_at`,
		hostID, stack, imageKey, time.Now().Unix())
	return err
}

// DeleteStackSetupMeta cleans up template link and setup dismissal rows when a stack is deleted.
func (s *Store) DeleteStackSetupMeta(ctx context.Context, hostID, stack string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM stack_setup_done WHERE host_id = ? AND stack = ?`, hostID, stack); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM stack_templates WHERE host_id = ? AND stack = ?`, hostID, stack)
	return err
}
