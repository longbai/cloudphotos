package cli

import (
	"errors"
	"fmt"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/catalog"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/spf13/cobra"
)

// AuthCommand wires QR sign-in, session validation and local logout.
// Providers supply only their login options and local session cleanup.
func (a *App) AuthCommand(configure func(*cobra.Command), logoutProfile func(string) error) *cobra.Command {
	cmd := &cobra.Command{Use: "auth", Short: "Manage the local cloud session"}
	var skip bool
	login := &cobra.Command{Use: "login", Short: "Sign in by QR code and index camera albums", Args: cobra.NoArgs}
	a.MetadataFlags(login)
	if configure != nil {
		configure(login)
	}
	login.Flags().BoolVar(&skip, "skip-scan", false, "Sign in without indexing")
	status := &cobra.Command{Use: "status", Short: "Check access online", Args: cobra.NoArgs}
	logout := &cobra.Command{Use: "logout", Short: "Remove local login data and keep the catalog", Args: cobra.NoArgs}
	for _, c := range []*cobra.Command{login, status, logout} {
		c.RunE = func(c *cobra.Command, _ []string) error {
			format, err := a.OutputFormat(false)
			if err != nil {
				return err
			}
			if !storage.ValidProfile(a.Profile) {
				return apperr.Usagef("invalid profile")
			}
			if c == logout {
				dir, err := a.ConfigPath()
				if err != nil {
					return err
				}
				if err = logoutProfile(storage.ProfileDir(dir, a.Profile)); err != nil {
					return err
				}
			} else if c == login && !skip {
				return a.RunScan(c, nil, false)
			} else {
				dir, err := a.ConfigPath()
				if err != nil {
					return err
				}
				var binding *catalog.Binding
				db, err := catalog.Open(dir, a.Profile, false)
				if err == nil {
					binding, err = db.Binding()
					db.Close()
				}
				if err != nil && !errors.Is(err, catalog.ErrNoProfile) {
					return err
				}
				_, _, closeGallery, err := a.OpenGallery(c.Context(), binding, c == login)
				if err != nil {
					return err
				}
				closeGallery()
			}
			if format == "json" {
				return a.WriteJSON(map[string]any{"authenticated": c != logout, "profile": a.Profile})
			}
			fmt.Fprintln(a.Out, a.Provider, c.Name(), "OK")
			return nil
		}
		cmd.AddCommand(c)
	}
	return cmd
}
