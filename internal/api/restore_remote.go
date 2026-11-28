package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// ---- restore from the remote backup storage on first start (M21C) ---------------------
//
// MOORAGE_RESTORE_FILE=remote takes the newest .mbk from the storage the MOORAGE_BACKUP_S3_*
// or MOORAGE_BACKUP_WEBDAV_* variables describe; remote:<name> takes that file. No new
// variables: a server rebuilt with the same .env restores itself.

// remoteRestoreSpec says whether file asks for a remote backup and which one ("" = newest).
func remoteRestoreSpec(file string) (name string, ok bool) {
	if file == "remote" {
		return "", true
	}
	if n, found := strings.CutPrefix(file, "remote:"); found {
		return n, true
	}
	return "", false
}

// fetchRemoteBackup downloads the backup into <data>/restore/ and returns its path and the
// backup password from the environment (the remote backups are encrypted with it).
func fetchRemoteBackup(ctx context.Context, name string, env map[string]string, dataDir string) (file, password string, err error) {
	cfg, _ := remoteBackupWithEnv(remoteBackupConfig{Provider: "off", S3Region: "auto", S3Prefix: "moorage/"}, env)
	if !cfg.Enabled {
		return "", "", errors.New("MOORAGE_RESTORE_FILE=remote: set MOORAGE_BACKUP_S3_ENDPOINT and MOORAGE_BACKUP_S3_BUCKET, or MOORAGE_BACKUP_WEBDAV_URL")
	}
	if name != "" && (path.Base(name) != name || !isBackupName(name)) {
		return "", "", fmt.Errorf("MOORAGE_RESTORE_FILE=remote:%s: give a backup file name like moorage-backup-20261128-040000.mbk", name)
	}
	allowPrivate := cfg.S3AllowPrivate
	if cfg.Provider == "webdav" {
		allowPrivate = cfg.WebDAVAllowPrivate
	}
	c := guardedClient(30*time.Minute, allowPrivate)
	defer c.CloseIdleConnections()

	var names []string
	if cfg.Provider == "s3" {
		if err := checkHTTPURL(cfg.S3Endpoint, true); err != nil {
			return "", "", fmt.Errorf("S3 endpoint: %w", err)
		}
		names, err = listS3Backups(ctx, c, cfg)
	} else {
		if err := checkHTTPURL(cfg.WebDAVURL, true); err != nil {
			return "", "", fmt.Errorf("WebDAV URL: %w", err)
		}
		names, err = listWebDAVBackups(ctx, c, cfg)
	}
	if err != nil {
		return "", "", fmt.Errorf("list the remote backups: %w", err)
	}
	pick := pickBackup(names, name)
	if pick == "" {
		found := "nothing"
		if len(names) > 0 {
			found = strings.Join(names, ", ")
		}
		return "", "", fmt.Errorf("no backup %q in the remote storage (%s, found: %s)", name, cfg.Provider, found)
	}

	dir := filepath.Join(dataDir, "restore")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	file = filepath.Join(dir, path.Base(pick))
	f, err := os.OpenFile(file, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", "", err
	}
	if cfg.Provider == "s3" {
		err = s3Request(ctx, c, cfg, http.MethodGet, "/"+cfg.S3Bucket+"/"+pick, "", nil, f)
	} else {
		err = webdavDownload(ctx, c, cfg, pick, f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(file)
		return "", "", fmt.Errorf("download %s: %w", pick, err)
	}
	return file, cfg.BackupPassword, nil
}

// pickBackup: the named backup, or the newest (names sort oldest first). S3 keys carry the
// prefix, so a name matches the key's last part.
func pickBackup(names []string, name string) string {
	if name == "" {
		if len(names) == 0 {
			return ""
		}
		return names[len(names)-1]
	}
	for _, n := range names {
		if path.Base(n) == name {
			return n
		}
	}
	return ""
}

func webdavDownload(ctx context.Context, c *http.Client, cfg remoteBackupConfig, name string, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(cfg.WebDAVURL, "/")+"/"+name, nil)
	if err != nil {
		return err
	}
	if cfg.WebDAVUsername != "" || cfg.WebDAVPassword != "" {
		req.SetBasicAuth(cfg.WebDAVUsername, cfg.WebDAVPassword)
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	_, err = io.Copy(w, resp.Body)
	return err
}
