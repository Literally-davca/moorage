// Package histbackup keeps a copy of a host's history.git in which every file except the
// compose files is encrypted with the admin's age public key, so it can be pushed to a Git
// remote. The copy only grows, so every push is a fast-forward.
package histbackup

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

const (
	sourceTrailer = "Moorage-Source: "
	keyTrailer    = "Moorage-Key: "
	maxArchive    = 1 << 30
)

// plainFiles are pushed as they are; everything else is encrypted.
var plainFiles = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}

// ParseRecipient reads an age public key.
func ParseRecipient(key string) (age.Recipient, error) {
	r, err := age.ParseX25519Recipient(strings.TrimSpace(key))
	if err != nil {
		return nil, errors.New("paste the age public key (it starts with age1)")
	}
	return r, nil
}

// Unpack writes the tar stream of a bare repository (a host's history export) into dir.
func Unpack(r io.Reader, dir string) error {
	tr := tar.NewReader(io.LimitReader(r, maxArchive))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.FromSlash(strings.TrimSuffix(h.Name, "/"))
		if !filepath.IsLocal(name) {
			return fmt.Errorf("history archive has an unsafe path %q", h.Name)
		}
		p := filepath.Join(dir, name)
		switch h.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(p, 0o700)
		case tar.TypeReg:
			if err = os.MkdirAll(filepath.Dir(p), 0o700); err == nil {
				var f *os.File
				if f, err = os.OpenFile(p, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err == nil {
					_, err = io.Copy(f, tr)
					if cerr := f.Close(); err == nil {
						err = cerr
					}
				}
			}
		}
		if err != nil {
			return err
		}
	}
}

// Mirror appends the versions of the repository at source that the copy at mirror doesn't
// have yet. It returns the copy, or nil when there is no history at all.
func Mirror(source, mirror, publicKey string) (*git.Repository, error) {
	rcpt, err := ParseRecipient(publicKey)
	if err != nil {
		return nil, err
	}
	publicKey = strings.TrimSpace(publicKey)
	src, err := git.PlainOpen(source)
	if err != nil {
		return nil, fmt.Errorf("open the history copy: %w", err)
	}
	dst, err := git.PlainOpen(mirror)
	if errors.Is(err, git.ErrRepositoryNotExists) {
		dst, err = git.PlainInitWithOptions(mirror, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: plumbing.Main}, Bare: true})
	}
	if err != nil {
		return nil, err
	}

	var tip *object.Commit
	done, doneKey := plumbing.ZeroHash, ""
	if ref, err := dst.Reference(plumbing.Main, true); err == nil {
		if tip, err = dst.CommitObject(ref.Hash()); err != nil {
			return nil, err
		}
		done, doneKey = plumbing.NewHash(trailer(tip.Message, sourceTrailer)), trailer(tip.Message, keyTrailer)
	}

	head, err := src.Reference(plumbing.Main, true)
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		if tip == nil {
			return nil, nil
		}
		return dst, nil
	}
	if err != nil {
		return nil, err
	}
	var todo []*object.Commit // newest first
	for h := head.Hash(); h != done; {
		c, err := src.CommitObject(h)
		if err != nil {
			return nil, err
		}
		todo = append(todo, c)
		if len(c.ParentHashes) == 0 {
			break
		}
		h = c.ParentHashes[0]
	}
	slices.Reverse(todo)

	m := &mirrorer{src: src, dst: dst, rcpt: rcpt, cache: map[plumbing.Hash]plumbing.Hash{}}
	// files the last copied version already has encrypted with this key stay as they are
	if tip != nil && doneKey == publicKey {
		if prev, err := src.CommitObject(done); err == nil {
			if err := m.remember(prev, tip); err != nil {
				return nil, err
			}
		}
	}
	for _, c := range todo {
		tree, err := m.tree(c.TreeHash, true)
		if err != nil {
			return nil, err
		}
		next := &object.Commit{Author: c.Author, Committer: c.Committer, TreeHash: tree,
			Message: strings.TrimRight(c.Message, "\n") + "\n" + sourceTrailer + c.Hash.String() + "\n" + keyTrailer + publicKey + "\n"}
		if tip != nil {
			next.ParentHashes = []plumbing.Hash{tip.Hash}
		}
		h, err := m.store(next)
		if err != nil {
			return nil, err
		}
		if err := dst.Storer.SetReference(plumbing.NewHashReference(plumbing.Main, h)); err != nil {
			return nil, err
		}
		if tip, err = dst.CommitObject(h); err != nil {
			return nil, err
		}
	}
	return dst, nil
}

func trailer(msg, key string) string {
	for _, l := range strings.Split(msg, "\n") {
		if v, ok := strings.CutPrefix(l, key); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

type mirrorer struct {
	src, dst *git.Repository
	rcpt     age.Recipient
	cache    map[plumbing.Hash]plumbing.Hash // plain blob → encrypted blob in dst
}

// remember notes which encrypted blob stands for which plain one.
func (m *mirrorer) remember(plain, enc *object.Commit) error {
	pt, err := plain.Tree()
	if err != nil {
		return err
	}
	et, err := enc.Tree()
	if err != nil {
		return err
	}
	return pt.Files().ForEach(func(f *object.File) error {
		if e, err := et.FindEntry(f.Name + ".age"); err == nil {
			m.cache[f.Hash] = e.Hash
		}
		return nil
	})
}

// tree copies the root (stack folders) or one stack folder, encrypting its files.
func (m *mirrorer) tree(hash plumbing.Hash, root bool) (plumbing.Hash, error) {
	t, err := m.src.TreeObject(hash)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	out := &object.Tree{}
	for _, e := range t.Entries {
		switch {
		case e.Mode == filemode.Dir:
			if e.Hash, err = m.tree(e.Hash, false); err != nil {
				return plumbing.ZeroHash, err
			}
		case !root && slices.Contains(plainFiles, e.Name):
			if e.Hash, err = m.blob(e.Hash, false); err != nil {
				return plumbing.ZeroHash, err
			}
		default:
			if e.Hash, err = m.blob(e.Hash, true); err != nil {
				return plumbing.ZeroHash, err
			}
			e.Name += ".age"
		}
		out.Entries = append(out.Entries, e)
	}
	sortName := func(e object.TreeEntry) string {
		if e.Mode == filemode.Dir {
			return e.Name + "/"
		}
		return e.Name
	}
	sort.Slice(out.Entries, func(i, j int) bool { return sortName(out.Entries[i]) < sortName(out.Entries[j]) })
	return m.store(out)
}

func (m *mirrorer) blob(hash plumbing.Hash, encrypt bool) (plumbing.Hash, error) {
	if h, ok := m.cache[hash]; encrypt && ok {
		return h, nil
	}
	b, err := m.src.BlobObject(hash)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	r, err := b.Reader()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if encrypt {
		var buf bytes.Buffer
		a := armor.NewWriter(&buf)
		w, err := age.Encrypt(a, m.rcpt)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		if _, err := w.Write(data); err != nil {
			return plumbing.ZeroHash, err
		}
		if err := errors.Join(w.Close(), a.Close()); err != nil {
			return plumbing.ZeroHash, err
		}
		data = buf.Bytes()
	}
	obj := m.dst.Storer.NewEncodedObject()
	obj.SetType(plumbing.BlobObject)
	ow, err := obj.Writer()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if _, err := ow.Write(data); err != nil {
		return plumbing.ZeroHash, err
	}
	if err := ow.Close(); err != nil {
		return plumbing.ZeroHash, err
	}
	h, err := m.dst.Storer.SetEncodedObject(obj)
	if err == nil && encrypt {
		m.cache[hash] = h
	}
	return h, err
}

func (m *mirrorer) store(o interface {
	Encode(plumbing.EncodedObject) error
}) (plumbing.Hash, error) {
	obj := m.dst.Storer.NewEncodedObject()
	if err := o.Encode(obj); err != nil {
		return plumbing.ZeroHash, err
	}
	return m.dst.Storer.SetEncodedObject(obj)
}
