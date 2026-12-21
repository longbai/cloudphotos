package gps2city

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/internal/browserhttp"
)

const citiesURL = "https://download.geonames.org/export/dump/cities15000.zip"

// DefaultPath returns the per-user database shared by all applications.
func DefaultPath() (string, error) {
	if path := os.Getenv("GPS2CITY_DB"); path != "" {
		return filepath.Abs(path)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "gps2city", "addresses.sqlite"), nil
}

// Initialize uses an existing database, or creates one from a local ZIP/CSV.
// Without a file, it prefers a cached cities15000.zip next to the database,
// downloading it from GeoNames only if absent. Returns newly imported rows.
func Initialize(ctx context.Context, db, file string) (int, error) {
	return InitializeWithCache(ctx, db, file, filepath.Dir(db))
}

// InitializeWithCache keeps GeoNames downloads in the application's cache directory.
func InitializeWithCache(ctx context.Context, db, file, cache string) (int, error) {
	return initialize(ctx, db, file, cache, &http.Client{Timeout: 5 * time.Minute})
}

func initialize(ctx context.Context, db, file, cache string, client *http.Client) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if _, err := os.Stat(db); err == nil {
		book, err := Open(db)
		if err != nil {
			return 0, err
		}
		book.Close()
		return 0, nil
	} else if !os.IsNotExist(err) {
		return 0, err
	}
	var n int
	var err error
	if file != "" {
		n, err = ImportFile(db, file)
	} else {
		file = filepath.Join(cache, "cities15000.zip")
		if _, e := os.Stat(file); os.IsNotExist(e) {
			n, err = download(ctx, db, file, client)
		} else {
			n, err = ImportFile(db, file)
		}
	}
	if errors.Is(err, os.ErrExist) {
		// A concurrent initializer atomically published its own complete database.
		b, e := Open(db)
		if e != nil {
			return 0, e
		}
		b.Close()
		return 0, nil
	}
	return n, err
}

// ImportFile adds a GeoNames ZIP or UTF-8 CSV to the database.
func ImportFile(db, file string) (int, error) {
	if strings.EqualFold(filepath.Ext(file), ".zip") {
		return ImportGeoNames(db, file)
	}
	f, err := os.Open(file)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return ImportCSV(db, f)
}

func download(ctx context.Context, db, file string, client *http.Client) (int, error) {
	if err := os.MkdirAll(filepath.Dir(db), 0700); err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, citiesURL, nil)
	if err != nil {
		return 0, err
	}
	resp, err := browserhttp.Client(client).Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("GeoNames HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".cities-*.zip")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, io.LimitReader(resp.Body, 64<<20))
	closeErr := tmp.Close()
	if err != nil {
		return 0, err
	}
	if closeErr != nil {
		return 0, closeErr
	}
	if n >= 64<<20 {
		return 0, fmt.Errorf("GeoNames archive exceeds 64 MiB")
	}
	count, err := ImportGeoNames(db, tmp.Name())
	if err != nil {
		return 0, err
	}
	if err = os.Link(tmp.Name(), file); os.IsExist(err) {
		err = nil
	}
	return count, err
}
