package cli

import (
	"context"
	"fmt"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/catalog"
	"github.com/longbai/cloudphotos/internal/gallery/source"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/spf13/cobra"
)

// Connection defers persistence until the profile's account has been checked.
type Connection struct {
	Client     source.IndexedClient
	Account    string
	Save       func(string) error
	AfterClose func()
}
type Connector func(ctx context.Context, dir string, interactive bool) (Connection, error)

// CheckAccount rejects a mismatched binding before writing any session data.
func (a *App) CheckAccount(b *catalog.Binding, key string) error {
	if b != nil && (b.Kind != catalog.KindCloud || len(b.Paths) != 1 || b.Paths[0] != key) {
		return apperr.Usagef("profile %q is bound to a different source or account; use another --profile", a.Profile)
	}
	return nil
}

// OpenGallery checks account identity before binding a scan or reading media.
func (a *App) OpenGallery(ctx context.Context, b *catalog.Binding, interactive bool) (source.IndexedClient, string, func(), error) {
	dir, err := a.ConfigPath()
	if err != nil {
		return nil, "", nil, err
	}
	if !storage.ValidProfile(a.Profile) {
		return nil, "", nil, apperr.Usagef("invalid profile")
	}
	conn, err := a.Connect(ctx, dir, interactive)
	if err != nil {
		return nil, "", nil, err
	}
	key := conn.Account
	closeGallery := func() {
		conn.Client.Close()
		if conn.AfterClose != nil {
			conn.AfterClose()
		}
	}
	if err := a.CheckAccount(b, key); err != nil {
		closeGallery()
		return nil, "", nil, err
	}
	if conn.Save != nil {
		if err := conn.Save(storage.ProfileDir(dir, a.Profile)); err != nil {
			closeGallery()
			return nil, "", nil, err
		}
	}
	return conn.Client, key, closeGallery, nil
}

// refresh checks the entire source before applying command-specific filters.
// Never initiate interactive authentication from a read.
func (a *App) refresh(cmd *cobra.Command, c *catalog.Catalog, b *catalog.Binding) error {
	ctx := cmd.Context()
	client, _, closeClient, err := a.OpenGallery(ctx, b, false)
	if err != nil {
		return err
	}
	defer closeClient()
	res, err := c.SyncCloud(ctx, client, nil)
	if err != nil {
		return err
	}
	for _, w := range res.Warnings {
		fmt.Fprintln(a.Err, "warning:", w)
	}
	book, err := a.openBook(cmd)
	if err != nil {
		return err
	}
	defer book.Close()
	if _, err = c.IndexAddresses(ctx, book); err != nil {
		return err
	}
	pending, err := c.HasPendingMetadata(ctx)
	if err != nil || !pending {
		return err
	}
	_, err = c.IndexMetadata(ctx, client, 2, nil, book)
	return err
}
