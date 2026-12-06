package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/moby/moby/client"

	"moorage/internal/stacksnap"
)

// ---- images in a snapshot (optional "Include images") ---------------------------------
//
// The hub saves each image of the stack with the engine's image API into a temporary
// folder, which the helper packs as the part "images" (images/<n>.tar + images/index.json).
// A restore loads an image only when the engine doesn't have it with the same tags.

const imagesPart = "images"

// SnapshotImage is one image of a stack, as the snapshot dialog shows it.
type SnapshotImage struct {
	ID       string   `json:"id"`
	Refs     []string `json:"refs"`
	Services []string `json:"services"`
	Size     int64    `json:"size"` // -1 = unknown
}

// snapImageEntry is one line of images/index.json.
type snapImageEntry struct {
	File string   `json:"file"`
	ID   string   `json:"id"`
	Refs []string `json:"refs"`
}

// snapshotImages lists the distinct images behind the stack's containers (or one service).
func (e *Engine) snapshotImages(ctx context.Context, stack, service string) ([]SnapshotImage, error) {
	st, err := e.GetStack(ctx, stack)
	if err != nil {
		return nil, err
	}
	byID := map[string]*SnapshotImage{}
	var order []string
	for _, c := range st.Containers {
		if service != "" && c.Service != service {
			continue
		}
		if c.ImageID == "" || c.Image == "" {
			continue
		}
		im := byID[c.ImageID]
		if im == nil {
			im = &SnapshotImage{ID: c.ImageID, Size: -1}
			byID[c.ImageID] = im
			order = append(order, c.ImageID)
		}
		if !contains(im.Refs, c.Image) {
			im.Refs = append(im.Refs, c.Image)
		}
		if !contains(im.Services, c.Service) {
			im.Services = append(im.Services, c.Service)
		}
	}
	out := make([]SnapshotImage, 0, len(order))
	for _, id := range order {
		im := byID[id]
		if res, err := e.api.ImageInspect(ctx, id); err == nil {
			im.Size = res.Size
		}
		out = append(out, *im)
	}
	return out, nil
}

func imagesSize(list []SnapshotImage) int64 {
	var n int64
	for _, im := range list {
		if im.Size > 0 {
			n += im.Size
		}
	}
	return n
}

// saveSnapshotImages writes every image to dir/<n>.tar (saved by tag, so a load brings the
// tags back) and dir/index.json.
func (e *Engine) saveSnapshotImages(ctx context.Context, op io.Writer, list []SnapshotImage, dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var index []snapImageEntry
	for i, im := range list {
		file := fmt.Sprintf("%d.tar", i)
		fmt.Fprintf(op, "Saving image %s (%s)…\n", im.Refs[0], humanBytes(im.Size))
		if err := e.saveImageFile(ctx, im.Refs, filepath.Join(dir, file)); err != nil {
			return fmt.Errorf("save image %s: %w", im.Refs[0], err)
		}
		index = append(index, snapImageEntry{File: file, ID: im.ID, Refs: im.Refs})
	}
	b, _ := json.MarshalIndent(index, "", "  ")
	return os.WriteFile(filepath.Join(dir, "index.json"), b, 0o600)
}

func (e *Engine) saveImageFile(ctx context.Context, refs []string, path string) error {
	rc, err := e.api.ImageSave(ctx, refs)
	if err != nil {
		return err
	}
	defer rc.Close()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, rc); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// snapshotHasImages reports whether the snapshot carries the images part.
func snapshotHasImages(m stacksnap.Manifest) bool { return snapshotHasKind(m, stacksnap.PartImage) }

func snapshotHasKind(m stacksnap.Manifest, kind string) bool {
	for _, p := range m.Parts {
		if p.Kind == kind {
			return true
		}
	}
	return false
}

// restoreSnapshotImages loads the images of a snapshot that the engine lacks (or has under
// other tags), before the stack starts.
func (e *Engine) restoreSnapshotImages(ctx context.Context, op io.Writer, file string) error {
	snapDir := filepath.Dir(file)
	tmp, err := os.MkdirTemp(snapDir, ".img-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	err = stacksnap.Extract(f, map[string]string{imagesPart: tmp})
	f.Close()
	if err != nil {
		return fmt.Errorf("read images from the snapshot: %w", err)
	}
	have := func(ref string) (string, bool) {
		res, err := e.api.ImageInspect(ctx, ref)
		if err != nil {
			return "", false
		}
		return res.ID, true
	}
	load := func(path string) error {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		res, err := e.api.ImageLoad(ctx, f, client.ImageLoadWithQuiet(true))
		if err != nil {
			return err
		}
		defer res.Close()
		_, _ = io.Copy(io.Discard, res)
		return nil
	}
	return loadMissingImages(op, tmp, have, load)
}

// loadMissingImages reads index.json in dir and loads each image whose ID or tags differ
// from what the engine has now (have answers for one ref).
func loadMissingImages(op io.Writer, dir string, have func(ref string) (string, bool), load func(path string) error) error {
	b, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil {
		return errors.New("the snapshot's image list is missing")
	}
	var index []snapImageEntry
	if err := json.Unmarshal(b, &index); err != nil {
		return fmt.Errorf("the snapshot's image list is unreadable: %w", err)
	}
	sort.SliceStable(index, func(i, j int) bool { return index[i].File < index[j].File })
	for _, en := range index {
		if filepath.Base(en.File) != en.File {
			return fmt.Errorf("unsafe image file %q in the snapshot", en.File)
		}
		same := len(en.Refs) > 0
		for _, ref := range en.Refs {
			if id, ok := have(ref); !ok || id != en.ID {
				same = false
			}
		}
		name := en.ID
		if len(en.Refs) > 0 {
			name = en.Refs[0]
		}
		if same {
			fmt.Fprintf(op, "Image %s is already here\n", name)
			continue
		}
		fmt.Fprintf(op, "Loading image %s…\n", name)
		if err := load(filepath.Join(dir, en.File)); err != nil {
			return fmt.Errorf("load image %s: %w", name, err)
		}
	}
	return nil
}
