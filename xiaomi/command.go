package xiaomi

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"time"

	media "github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/cli"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/spf13/cobra"
)

func Command(out, log io.Writer) *cobra.Command {
	return command(out, log, http.DefaultTransport)
}

func command(out, log io.Writer, rt http.RoundTripper) *cobra.Command {
	a := &cli.App{Provider: storage.Xiaomi, CloudOnly: true, Out: out, Err: log}
	a.Connect = func(ctx context.Context, base string, interactive bool) (cli.Connection, error) {
		return connect(ctx, storage.ProfileDir(base, a.Profile), a.Err, rt, interactive)
	}
	root := cli.NewRoot(a)
	root.Short = "Read Xiaomi Cloud albums"
	root.AddCommand(a.AuthCommand(func(login *cobra.Command) {
		login.Short = "Sign in with a terminal QR code and index Xiaomi Cloud albums"
	}, storage.RemoveSession))
	return root
}

func connect(ctx context.Context, dir string, log io.Writer, rt http.RoundTripper, interactive bool) (cli.Connection, error) {
	s, err := cli.ProfileSession(dir, "Xiaomi Cloud", interactive, func(s session) string {
		if s.Token == "" {
			return ""
		}
		return s.UserID
	}, func(session) (session, error) { return newClient(rt).login(ctx, log) })
	if err != nil {
		return cli.Connection{}, err
	}
	c := newClient(rt)
	if err = c.check(ctx, s); err != nil {
		return cli.Connection{}, apperr.Wrap(apperr.Login, err)
	}
	key := fmt.Sprintf("xiaomi-%x", sha256.Sum256([]byte(s.UserID)))
	mediaRT, closeMedia := media.CloneTransport(rt, 45*time.Second)
	g := &gallery{client: c, key: key, closeIdle: closeMedia, media: &http.Client{Transport: mediaRT, CheckRedirect: mediaRedirect}}
	return cli.SessionConnection(g, s, interactive), nil
}
