package apple

import (
	"context"
	"io"
	"net/http"
	"os"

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
	}, storage.RemoveSession))
	return root
}

func connect(ctx context.Context, dir string, rt http.RoundTripper, interactive bool, opts loginOpts) (cli.Connection, error) {
	s, err := cli.ProfileSession(dir, "iCloud", interactive, func(s session) string {
		if !s.valid() {
			return ""
		}
		return s.DSID
	}, func(old session) (session, error) {
		opts.previous = old
		return newAuthClient(rt, opts.ep, "").login(ctx, opts)
	})
	if err != nil {
		return cli.Connection{}, err
	}
	g, err := newGallery(s, rt)
	if err != nil {
		return cli.Connection{}, err
	}
	if err := g.check(ctx); err != nil {
		g.Close()
		return cli.Connection{}, apperr.Wrap(apperr.Login, err)
	}
	return cli.SessionConnection(g, s, interactive), nil
}
