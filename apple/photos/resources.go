package photos

import (
	"os"
	"path/filepath"
	"strings"
)

// Index only companion files. Re-scanning the same originals subdirectory for
// every possible RAW extension is prohibitively expensive on large libraries.
type resourceIndex struct {
	lib        *os.Root
	companions map[string]map[string]string
}

func (idx resourceIndex) find(a *Asset) error {
	if a.UUID == "" || filepath.Base(a.UUID) != a.UUID || !filepath.IsLocal(a.UUID) {
		return nil
	}
	if a.Missing {
		thumb := filepath.Join("resources", "derivatives", "masters", a.UUID[:1], a.UUID+"_4_5005_c.jpeg")
		if st, err := idx.lib.Stat(thumb); err == nil && st.Mode().IsRegular() {
			a.PreviewPath = filepath.Join(idx.lib.Name(), thumb)
		}
		for _, suffix := range []string{"_1_201_a.jpeg", "_1_105_c.jpeg", "_1_102_o.jpeg", "_1_5005_c.jpeg", "_1_5003_c.jpeg"} {
			rel := filepath.Join("resources", "derivatives", a.UUID[:1], a.UUID+suffix)
			if st, err := idx.lib.Stat(rel); err == nil && st.Mode().IsRegular() {
				a.PreviewPath = filepath.Join(idx.lib.Name(), rel)
				break
			}
		}
	}
	if a.Edited {
		for _, rel := range []string{filepath.Join("resources", "adjustments", a.UUID[:1], a.UUID+".AAE"), filepath.Join("originals", a.UUID[:1], a.UUID+".AAE"), filepath.Join("resources", "renders", a.UUID[:1], a.UUID+"_1_201_a.aae")} {
			if st, err := idx.lib.Stat(rel); err == nil && st.Mode().IsRegular() {
				a.AAEPath = filepath.Join(idx.lib.Name(), rel)
				break
			}
		}
		base := filepath.Join("resources", "renders", a.UUID[:1], a.UUID)
		suffixes := []string{"_1_201_a.jpeg", "_1_201_a.heic", "_1_201_a.jpg", "_1_201_a.png", "_1_201_a.tiff"}
		if a.Movie {
			suffixes = []string{"_2_0_a.mov", "_2_0_a.mp4"}
		}
		for _, s := range suffixes {
			st, err := idx.lib.Stat(base + s)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			if st.Mode().IsRegular() {
				a.EditedPath = filepath.Join(idx.lib.Name(), base+s)
				break
			}
		}
	}
	if a.Edited && !a.Movie {
		name := filepath.Join("resources", "renders", a.UUID[:1], a.UUID+"_2_100_a.mov")
		st, err := idx.lib.Stat(name)
		if err == nil && st.Mode().IsRegular() {
			a.EditedLivePath = filepath.Join(idx.lib.Name(), name)
			a.Live = true
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if a.Path == "" || a.Movie {
		return nil
	}
	dir, err := filepath.Rel(idx.lib.Name(), filepath.Dir(a.Path))
	if err != nil {
		return err
	}
	files, ok := idx.companions[dir]
	if !ok {
		files = map[string]string{}
		idx.companions[dir] = files
		folder, err := idx.lib.Open(dir)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		defer folder.Close()
		entries, err := folder.ReadDir(-1)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !e.Type().IsRegular() {
				continue
			}
			name := e.Name()
			ext := filepath.Ext(name)
			stem := strings.TrimSuffix(name, ext)
			if strings.HasSuffix(stem, "_3") && strings.EqualFold(ext, ".mov") || strings.HasSuffix(stem, "_4") {
				files[stem] = filepath.Join(idx.lib.Name(), dir, name)
			}
		}
	}
	stem := strings.TrimSuffix(filepath.Base(a.Path), filepath.Ext(a.Path))
	a.LivePath = files[stem+"_3"]
	a.Live = a.Live || a.LivePath != ""
	a.RawPath = files[stem+"_4"]
	return nil
}
