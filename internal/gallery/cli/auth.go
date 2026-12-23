package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/catalog"
	"github.com/longbai/cloudphotos/internal/gallery/source"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/spf13/cobra"
)

// AuthTree shares command registration and local validation. Providers with
// additional sign-in modes may supply their own execution and output.
func (a *App) AuthTree(configure func(login, status *cobra.Command), run func(cmd *cobra.Command, dir, format string, skipScan bool) error) *cobra.Command {
	cmd := &cobra.Command{Use: "auth", Short: "Manage the local cloud session"}
	var skip bool
	login := &cobra.Command{Use: "login", Short: "Sign in by QR code and index camera albums", Args: cobra.NoArgs}
	a.MetadataFlags(login)
	login.Flags().BoolVar(&skip, "skip-scan", false, "Sign in without indexing")
	status := &cobra.Command{Use: "status", Short: "Check access online", Args: cobra.NoArgs}
	logout := &cobra.Command{Use: "logout", Short: "Remove local login data and keep the catalog", Args: cobra.NoArgs}
	configure(login, status)
	for _, c := range []*cobra.Command{login, status, logout} {
		c.RunE = func(c *cobra.Command, _ []string) error {
			format, err := a.OutputFormat(false)
			if err != nil {
				return err
			}
			if !storage.ValidProfile(a.Profile) {
				return apperr.Usagef("invalid profile")
			}
			dir, err := a.ConfigPath()
			if err != nil {
				return err
			}
			return run(c, dir, format, skip)
		}
		cmd.AddCommand(c)
	}
	return cmd
}

// AuthCommand wires QR sign-in, online session validation and local logout.
func (a *App) AuthCommand(configure func(*cobra.Command), logoutProfile func(string) error) *cobra.Command {
	return a.AuthTree(func(login, status *cobra.Command) {
		if configure != nil {
			configure(login)
		}
	}, func(c *cobra.Command, dir, format string, skip bool) error {
		login := c.Name() == "login"
		logout := c.Name() == "logout"
		if logout {
			if err := logoutProfile(storage.ProfileDir(dir, a.Profile)); err != nil {
				return err
			}
		} else if login && !skip {
			return a.RunScan(c, nil, false)
		} else {
			var binding *catalog.Binding
			db, err := catalog.Open(dir, a.Profile, false)
			if err == nil {
				binding, err = db.Binding()
				db.Close()
			}
			if err != nil && !errors.Is(err, catalog.ErrNoProfile) {
				return err
			}
			_, _, closeGallery, err := a.OpenGallery(c.Context(), binding, login)
			if err != nil {
				return err
			}
			closeGallery()
		}
		if format == "json" {
			return a.WriteJSON(map[string]any{"authenticated": !logout, "profile": a.Profile})
		}
		fmt.Fprintln(a.Out, a.Provider, c.Name(), "OK")
		return nil
	})
}

// ProfileSession reads an existing session without prompting. Only an explicit
// login may replace an invalid session, and a known account must still match.
func ProfileSession[S any](dir, label string, interactive bool, account func(S) string, login func(S) (S, error)) (S, error) {
	var old, zero S
	data, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil && !os.IsNotExist(err) {
		return zero, err
	}
	if err == nil && (json.Unmarshal(data, &old) != nil || account(old) == "") {
		if !interactive {
			return zero, apperr.New(apperr.Login, "%s session file is corrupt; run 'auth login'", label)
		}
		old = zero
	}
	if !interactive {
		if account(old) == "" {
			return zero, apperr.New(apperr.Login, "not signed in to %s; run 'auth login'", label)
		}
		return old, nil
	}
	current, err := login(old)
	if err != nil {
		return zero, apperr.Wrap(apperr.Login, err)
	}
	if id := account(old); id != "" && id != account(current) {
		return zero, apperr.New(apperr.Mismatch, "%s account does not match the current profile; use another --profile", label)
	}
	return current, nil
}

// SessionConnection defers writing a verified session until OpenGallery checks the binding.
func SessionConnection(client source.IndexedClient, session any, interactive bool) Connection {
	conn := Connection{Client: client, Account: client.Key()}
	if interactive {
		conn.Save = func(dir string) error { return storage.SaveSession(dir, session) }
	}
	return conn
}
