package exporter

import (
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/longbai/cloudphotos/apple/photos"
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
	if o.Preview || o.Thumbnail || o.PreviewIfMissing && a.Missing {
		source := a.Path
		if a.Missing {
			source = a.EditedPath
			if source == "" {
				source = a.PreviewPath
			}
		}
		if o.Preview || o.PreviewIfMissing && a.Missing {
			items = append(items, resource{"preview", source})
		}
		if o.Thumbnail {
			items = append(items, resource{"thumbnail", source})
		}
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
	if !o.Dry && (path == "" || o.ExifTool && r.kind != "aae" || o.transform(a)) {
		var err error
		temp, err = os.MkdirTemp("", "applephotos-export-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(temp)
		if path == "" {
			kind := r.kind
			if kind == "thumbnail" || kind == "preview" {
				kind = "original"
			}
			if r.kind == "original" && o.Reference != nil {
				path, err = o.Reference(a.UUID, temp)
				if err != nil && o.Download != nil {
					path, err = o.Download(a.UUID, kind, temp)
				}
			} else {
				path, err = o.Download(a.UUID, kind, temp)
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
		if o.transform(a) {
			path, err = convert(path, temp, a, o.Quality, true)
			if err != nil {
				return err
			}
		}
		if o.ExifTool && r.kind != "aae" {
			if err := WriteMetadata(path, a, false); err != nil {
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

// WriteMetadata uses ExifTool's default backup policy for in-place commands.
func WriteMetadata(path string, a photos.Asset, backup bool) error {
	return (MetadataOptions{}).Write(path, a, backup)
}

// MetadataOptions controls additional potentially sensitive EXIF fields.
type MetadataOptions struct{ DatesOnly, GPS, Rating, Faces bool }

func (o MetadataOptions) Write(path string, a photos.Asset, backup bool) error {
	args := []string{"-P", "-XMP-dc:Title=" + a.Title, "-XMP-dc:Description=" + a.Description, "-XMP-dc:Subject="}
	if !backup {
		args = append(args, "-overwrite_original")
	}
	for _, k := range a.Keywords {
		args = append(args, "-XMP-dc:Subject="+k)
	}
	if !a.Date.IsZero() {
		args = append(args, "-XMP-photoshop:DateCreated="+a.Date.Format("2006:01:02 15:04:05Z07:00"))
	}
	if o.DatesOnly {
		if a.Date.IsZero() {
			return fmt.Errorf("missing capture time")
		}
		args = []string{"-P", "-XMP-exif:DateTimeOriginal=" + a.Date.Format("2006:01:02 15:04:05-07:00")}
		if a.Movie {
			args = append(args, "-Keys:CreationDate="+a.Date.Format("2006:01:02 15:04:05-07:00"))
		} else {
			args = append(args, "-EXIF:DateTimeOriginal="+a.Date.Format("2006:01:02 15:04:05"), "-EXIF:OffsetTimeOriginal="+a.Date.Format("-07:00"))
		}
		if !backup {
			args = append(args, "-overwrite_original")
		}
	}
	if o.GPS && a.Location != nil {
		lat, lon := a.Location[0], a.Location[1]
		if math.Abs(lat) > 90 || math.Abs(lon) > 180 {
			return fmt.Errorf("invalid GPS coordinates")
		}
		args = append(args, fmt.Sprintf("-XMP-exif:GPSLatitude=%.9f", lat), fmt.Sprintf("-XMP-exif:GPSLongitude=%.9f", lon))
	}
	if o.Rating && a.Rating >= 0 && a.Rating <= 5 {
		args = append(args, fmt.Sprintf("-XMP-xmp:Rating=%d", a.Rating))
	}
	if o.Faces && a.Width > 0 && a.Height > 0 {
		var regions []string
		for _, f := range a.Faces {
			if f.Name == "" || f.Size <= 0 {
				continue
			}
			name := strings.NewReplacer("|", "||", ",", "|,", "]", "|]", "}", "|}", "[", "|[", "{", "|{").Replace(f.Name)
			size := f.Size * float64(max(a.Width, a.Height))
			regions = append(regions, fmt.Sprintf("{Type=Face,Name=%s,Area={Unit=normalized,X=%f,Y=%f,W=%f,H=%f}}", name, f.X, 1-f.Y, size/float64(a.Width), size/float64(a.Height)))
		}
		if len(regions) > 0 {
			args = append(args, fmt.Sprintf("-XMP-mwg-rs:RegionInfo={AppliedToDimensions={W=%d,H=%d,Unit=pixel},RegionList=[%s]}", a.Width, a.Height, strings.Join(regions, ",")))
		}
	}
	args = append(args, path)
	data, err := exec.Command("exiftool", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("exiftool: %w: %s", err, strings.TrimSpace(string(data)))
	}
	return nil
}
