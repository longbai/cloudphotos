package exporter

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/longbai/cloudphotos/apple2/photos"
)

type DownloadFunc func(uuid, kind, dir string) (string, error)
type resource struct{ kind, path string }

func (o Options) resources(a photos.Asset) []resource {
	return o.available(a, nil)
}
func (o Options) available(a photos.Asset, cloud map[string]bool) []resource {
	var items []resource
	if !o.SkipOriginal && !(o.SkipOriginalIfEdited && a.Edited) {
		p := a.Path
		if a.Missing {
			p = ""
		}
		items = append(items, resource{"original", p})
	}
	if a.Edited && !o.SkipEdited {
		items = append(items, resource{"edited", a.EditedPath})
	}
	if a.Live && !o.SkipLive {
		items = append(items, resource{"live", a.LivePath})
	}
	if (a.EditedLivePath != "" || cloud["edited-live"]) && !o.SkipLive && !o.SkipEdited {
		items = append(items, resource{"edited-live", a.EditedLivePath})
	}
	if (a.RawPath != "" || cloud["raw"]) && !o.SkipRaw {
		items = append(items, resource{"raw", a.RawPath})
	}
	if o.AAE && (a.AAEPath != "" || cloud["aae"]) {
		items = append(items, resource{"aae", a.AAEPath})
	}
	return items
}

// Prepare downloaded or metadata-modified bytes outside the library. The
// sidecar retains the stable library path, never a temporary filename.
func (o Options) prepare(lib *os.Root, a photos.Asset, r resource, save func(*os.Root, string, photos.Asset) error) error {
	a.Resource = r.kind
	source := lib
	path := r.path
	var temp string
	if !o.Dry && (path == "" || o.ExifTool && r.kind != "aae") {
		var err error
		temp, err = os.MkdirTemp("", "applephotos-export-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(temp)
		if path == "" {
			if r.kind == "original" && o.Reference != nil {
				path, err = o.Reference(a.UUID, temp)
				if err != nil && o.Download != nil {
					path, err = o.Download(a.UUID, r.kind, temp)
				}
			} else {
				path, err = o.Download(a.UUID, r.kind, temp)
			}
			if err != nil {
				return fmt.Errorf("download %s %s: %w", a.UUID, r.kind, err)
			}
			if filepath.Dir(path) != temp {
				return fmt.Errorf("unexpected download path %q", path)
			}
		} else {
			rel, err := filepath.Rel(lib.Name(), path)
			if err != nil {
				return err
			}
			in, err := lib.Open(rel)
			if err != nil {
				return err
			}
			defer in.Close()
			path = filepath.Join(temp, "copy"+filepath.Ext(path))
			f, err := os.Create(path)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, in)
			closeErr := f.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
		}
		source, err = os.OpenRoot(temp)
		if err != nil {
			return err
		}
		defer source.Close()
		if o.ExifTool && r.kind != "aae" {
			if err := writeExportMetadata(path, a); err != nil {
				return err
			}
		}
	}
	if r.kind != "original" {
		a.Path = r.path
		if a.Path == "" {
			a.Path = "resource" + filepath.Ext(path)
			if path == "" {
				a.Path = map[string]string{"live": "resource.mov", "edited": "resource.jpeg"}[r.kind]
			}
		}
	}
	return save(source, path, a)
}

// writeExportMetadata only runs on a staged export copy.
func writeExportMetadata(path string, a photos.Asset) error {
	args := []string{"-P", "-XMP-dc:Title=" + a.Title, "-XMP-dc:Description=" + a.Description, "-XMP-dc:Subject="}
	args = append(args, "-overwrite_original")
	for _, k := range a.Keywords {
		args = append(args, "-XMP-dc:Subject="+k)
	}
	if !a.Date.IsZero() {
		args = append(args, "-XMP-photoshop:DateCreated="+a.Date.Format("2006:01:02 15:04:05Z07:00"))
	}
	args = append(args, path)
	data, err := exec.Command("exiftool", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("exiftool: %w: %s", err, strings.TrimSpace(string(data)))
	}
	return nil
}
