package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// GitStack links a stack to a repository (M21G).
type GitStack struct {
	HostID        string    `json:"hostId"`
	Stack         string    `json:"stack"`
	URL           string    `json:"url"`
	Branch        string    `json:"branch"`
	Path          string    `json:"path"`
	Auth          string    `json:"auth"` // none | token | ssh
	Secret        string    `json:"-"`
	SSHHostKey    string    `json:"sshHostKey,omitempty"`
	AutoDeploy    bool      `json:"autoDeploy"`
	Previews      bool      `json:"previews"`
	WebhookHash   string    `json:"-"`
	LastCommit    string    `json:"lastCommit"`
	PendingCommit string    `json:"pendingCommit,omitempty"`
	LastCheck     time.Time `json:"lastCheck,omitzero"`
	LastError     string    `json:"lastError,omitempty"`
	// PreviewOf is the stack this one previews a branch of (M21H); "" for a normal link.
	PreviewOf string `json:"previewOf,omitempty"`
}

const gitCols = `host_id, stack, url, branch, path, auth, secret, ssh_host_key, auto_deploy, previews, webhook_hash,
	last_commit, pending_commit, last_check, last_error, preview_of`

func scanGit(row interface{ Scan(...any) error }) (GitStack, error) {
	var g GitStack
	var check int64
	err := row.Scan(&g.HostID, &g.Stack, &g.URL, &g.Branch, &g.Path, &g.Auth, &g.Secret, &g.SSHHostKey, &g.AutoDeploy, &g.Previews,
		&g.WebhookHash, &g.LastCommit, &g.PendingCommit, &check, &g.LastError, &g.PreviewOf)
	if check > 0 {
		g.LastCheck = time.Unix(check, 0).UTC()
	}
	return g, err
}

// SaveGitStack adds or replaces a link.
func (s *Store) SaveGitStack(ctx context.Context, g GitStack) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO git_stacks (`+gitCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		g.HostID, g.Stack, g.URL, g.Branch, g.Path, g.Auth, g.Secret, g.SSHHostKey, g.AutoDeploy, g.Previews, g.WebhookHash,
		g.LastCommit, g.PendingCommit, g.LastCheck.Unix(), g.LastError, g.PreviewOf)
	return err
}

// GitStacks lists every link.
func (s *Store) GitStacks(ctx context.Context) ([]GitStack, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+gitCols+` FROM git_stacks ORDER BY host_id, stack`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GitStack
	for rows.Next() {
		g, err := scanGit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GitStackOf returns a stack's link; ok=false when it has none.
func (s *Store) GitStackOf(ctx context.Context, hostID, stack string) (GitStack, bool, error) {
	g, err := scanGit(s.db.QueryRowContext(ctx, `SELECT `+gitCols+` FROM git_stacks WHERE host_id = ? AND stack = ?`, hostID, stack))
	if errors.Is(err, sql.ErrNoRows) {
		return GitStack{}, false, nil
	}
	return g, err == nil, err
}

// GitStackByWebhook finds the link a webhook token (its SHA-256) belongs to.
func (s *Store) GitStackByWebhook(ctx context.Context, hash string) (GitStack, bool, error) {
	if hash == "" {
		return GitStack{}, false, nil
	}
	g, err := scanGit(s.db.QueryRowContext(ctx, `SELECT `+gitCols+` FROM git_stacks WHERE webhook_hash = ?`, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return GitStack{}, false, nil
	}
	return g, err == nil, err
}

// DeleteGitStack removes a link (Detach from Git, or the stack is gone).
func (s *Store) DeleteGitStack(ctx context.Context, hostID, stack string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM git_stacks WHERE host_id = ? AND stack = ?`, hostID, stack)
	return err
}
