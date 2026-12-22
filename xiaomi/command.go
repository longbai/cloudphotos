package xiaomi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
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
	}, func(dir string) error {
		err := os.Remove(filepath.Join(dir, "session.json"))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}))
	return root
}

func connect(ctx context.Context, dir string, log io.Writer, rt http.RoundTripper, interactive bool) (cli.Connection, error) {
	var old session
	data, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return cli.Connection{}, err
	}
	if err == nil && (json.Unmarshal(data, &old) != nil || old.UserID == "" || old.Token == "") {
		if !interactive {
			return cli.Connection{}, apperr.New(apperr.Login, "Xiaomi session file is corrupt; run 'xiaomi auth logout' first")
		}
		old = session{}
	}
	s := old
	if interactive {
		s, err = newClient(rt).login(ctx, log)
		if err != nil {
			return cli.Connection{}, apperr.Wrap(apperr.Login, err)
		}
		if old.UserID != "" && old.UserID != s.UserID {
			return cli.Connection{}, apperr.New(apperr.Mismatch, "Xiaomi account does not match the current profile; use another --profile")
		}
	} else if s.Token == "" {
		return cli.Connection{}, apperr.New(apperr.Login, "not signed in to Xiaomi Cloud; run 'xiaomi auth login'")
	}
	c := newClient(rt)
	if err = c.check(ctx, s); err != nil {
		return cli.Connection{}, apperr.Wrap(apperr.Login, err)
	}
	key := fmt.Sprintf("xiaomi-%x", sha256.Sum256([]byte(s.UserID)))
	mediaRT, closeMedia := media.CloneTransport(rt, 45*time.Second)
	g := &gallery{client: c, key: key, closeIdle: closeMedia, media: &http.Client{Transport: mediaRT, CheckRedirect: mediaRedirect}}
	conn := cli.Connection{Client: g, Account: key}
	if interactive {
		conn.Save = func(dir string) error { return storage.SaveSession(dir, s) }
	}
	return conn, nil
}
