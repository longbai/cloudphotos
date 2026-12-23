package apple

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/cli"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/spf13/cobra"
)

func Command(out, log io.Writer) *cobra.Command {
	return command(out, log, http.DefaultTransport, os.Stdin, authEndpoints{})
}

func command(out, log io.Writer, rt http.RoundTripper, in io.Reader, ep authEndpoints) *cobra.Command {
	var opts loginOpts
	a := &cli.App{Provider: storage.Apple, CloudOnly: true, Out: out, Err: log}
	a.Connect = func(ctx context.Context, base string, interactive bool) (cli.Connection, error) {
		runOpts := opts
		runOpts.in = in
		runOpts.out = a.Err
		if ep.authBase != "" {
			runOpts.ep = ep
		} else {
			runOpts.ep = defaultEndpoints(opts.china)
		}
		return connect(ctx, storage.ProfileDir(base, a.Profile), rt, interactive, runOpts)
	}
	root := cli.NewRoot(a)
	root.Short = "Read iCloud Photos directly over the web (pure Go, cross-platform)"
	root.AddCommand(a.AuthCommand(func(login *cobra.Command) {
		login.Short = "Sign in to iCloud Photos with Apple ID (SRP-6a + 2FA) and index albums"
		login.Flags().StringVar(&opts.appleID, "apple-id", "", "Apple ID email address")
		login.Flags().BoolVar(&opts.passwordStdin, "password-stdin", false, "Read the Apple ID password from stdin")
		login.Flags().BoolVar(&opts.china, "china", false, "Use iCloud China Mainland endpoints (icloud.com.cn)")
	}, func(dir string) error {
		err := os.Remove(filepath.Join(dir, "session.json"))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}))
	return root
}

func connect(ctx context.Context, dir string, rt http.RoundTripper, interactive bool, opts loginOpts) (cli.Connection, error) {
	var old session
	data, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return cli.Connection{}, err
	}
	if err == nil && (json.Unmarshal(data, &old) != nil || !old.valid()) {
		if !interactive {
			return cli.Connection{}, apperr.New(apperr.Login, "iCloud session file is corrupt; run 'apple auth logout' or 'apple auth login'")
		}
		old = session{}
	}
	s := old
	if interactive {
		opts.previous = old
		s, err = newAuthClient(rt, opts.ep, "").login(ctx, opts)
		if err != nil {
			return cli.Connection{}, apperr.Wrap(apperr.Login, err)
		}
		if old.DSID != "" && old.DSID != s.DSID {
			return cli.Connection{}, apperr.New(apperr.Mismatch, "iCloud account does not match the current profile; use another --profile")
		}
	} else if !s.valid() {
		return cli.Connection{}, apperr.New(apperr.Login, "not signed in to iCloud; run 'apple auth login'")
	}
	g, err := newGallery(s, rt)
	if err != nil {
		return cli.Connection{}, err
	}
	if err := g.check(ctx); err != nil {
		g.Close()
		return cli.Connection{}, apperr.Wrap(apperr.Login, err)
	}
	conn := cli.Connection{Client: g, Account: g.key}
	if interactive {
		conn.Save = func(dir string) error { return storage.SaveSession(dir, s) }
	}
	return conn, nil
}
