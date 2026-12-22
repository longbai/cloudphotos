// Package cloud defines the read-only media contract for all providers.
package cloud

import (
	"context"
	"io"
	"os"

	"github.com/longbai/cloudphotos/internal/gallery/model"
)

// Downloader opens a resource belonging to this account. Offsets are bytes.
// A client without range support rejects nonzero offsets.
type Downloader interface {
	OpenStream(context.Context, model.Resource, int64) (io.ReadCloser, error)
}

// Client represents an authorized library. Previews returns one result per
// resource in order. The caller closes each stream and then the client.
// Listing, login, and metadata lookups are separate capabilities.
type Client interface {
	Downloader
	Previews(ctx context.Context, resources []model.Resource, large bool) ([]Preview, error)
	Close() error
}

// Preview contains encoded image bytes, never an original resource.
type Preview struct {
	Data []byte
	Err  error
}

// SavePreview publishes a complete cached image by atomic rename.
func SavePreview(cache, path string, data []byte) error {
	f, err := os.CreateTemp(cache, ".preview-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
