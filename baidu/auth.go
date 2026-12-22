// Package baidu exposes only camera backup albums in Baidu Netdisk.
package baidu

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/longbai/cloudphotos/internal/chrome"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/cli"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/spf13/cobra"
)

const home = "https://pan.baidu.com/"

type session struct {
	Cookies map[string]string `json:"cookies"`
}

func Command(out, log io.Writer) *cobra.Command {
	return command(out, log, login, http.DefaultTransport)
}

type signIn func(context.Context, io.Writer, string, bool) (session, error)

func command(out, log io.Writer, sign signIn, transport http.RoundTripper) *cobra.Command {
	var browser bool
	a := &cli.App{Provider: storage.Baidu, CloudOnly: true, Out: out, Err: log}
	a.Connect = func(ctx context.Context, root string, interactive bool) (cli.Connection, error) {
		var s session
		if interactive {
			var err error
			s, err = sign(ctx, a.Err, storage.ProfileDir(root, a.Profile), browser)
			if err != nil {
				return cli.Connection{}, apperr.Wrap(apperr.Login, err)
			}
		} else {
			data, err := os.ReadFile(filepath.Join(storage.ProfileDir(root, a.Profile), "session.json"))
			if err != nil || json.Unmarshal(data, &s) != nil || len(s.Cookies) == 0 {
				return cli.Connection{}, loginRequired()
			}
		}
		c := newClient(s, transport)
		key, err := c.identity(ctx)
		if err != nil {
			return cli.Connection{}, err
		}
		c.key = key
		conn := cli.Connection{Client: c, Account: key}
		if interactive {
			conn.Save = func(dir string) error { return storage.SaveSession(dir, s) }
		}
		return conn, nil
	}
	cmd := cli.NewRoot(a)
	cmd.Short = "Read Baidu Netdisk camera backups"
	cmd.AddCommand(a.AuthCommand(func(login *cobra.Command) {
		login.Flags().BoolVar(&browser, "browser", false, "Open the official login window instead of showing the QR code in the terminal")
	}, func(dir string) error {
		err := os.Remove(filepath.Join(dir, "session.json"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return os.RemoveAll(filepath.Join(dir, "baidu-browser"))
	}))
	return cmd
}

func loginRequired() error {
	return apperr.New(apperr.Login, "Baidu Netdisk session unavailable; run 'auth login' with the same --profile")
}

func (s *session) addCookie(name, value string) {
	switch name {
	case "BDUSS", "STOKEN", "BAIDUID", "BAIDUID_BFESS", "BDUSS_BFESS", "PANWEB", "PANPSC":
		s.Cookies[name] = value
	}
}

func login(ctx context.Context, log io.Writer, root string, browser bool) (session, error) {
	dir := filepath.Join(root, "baidu-browser")
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	if !browser {
		return newPassportLogin(http.DefaultTransport).login(ctx, log)
	}
	fmt.Fprintln(log, "Scan the QR code in the dedicated Chrome window with the Baidu Netdisk app and confirm on your phone.")
	b, err := chrome.Open(ctx, dir, home, false)
	if err != nil {
		return session{}, err
	}
	defer b.Close()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return session{}, ctx.Err()
		case <-ticker.C:
			var reply struct {
				Cookies []struct{ Name, Value string }
			}
			if err = b.Call(ctx, "Network.getCookies", map[string]any{"urls": []string{home + "api/gettemplatevariable", pcs + "file"}}, &reply); err != nil {
				return session{}, err
			}
			s := session{Cookies: map[string]string{}}
			for _, cookie := range reply.Cookies {
				s.addCookie(cookie.Name, cookie.Value)
			}
			if s.Cookies["BDUSS"] != "" || s.Cookies["BDUSS_BFESS"] != "" {
				if _, err := newClient(s, http.DefaultTransport).identity(ctx); err == nil {
					return s, nil
				} else if apperr.Code(err) != apperr.Login {
					return session{}, err
				}
			}
		}
	}
}

func (c *Client) identity(ctx context.Context) (string, error) {
	var info struct {
		Result struct {
			UK json.Number `json:"uk"`
		} `json:"result"`
	}
	if err := c.api(ctx, "gettemplatevariable", url.Values{"fields": {`["uk"]`}}, &info); err != nil {
		return "", err
	}
	uk, err := info.Result.UK.Int64()
	if err != nil || uk <= 0 {
		return "", loginRequired()
	}
	return fmt.Sprintf("baidu-%x", sha256.Sum256([]byte(info.Result.UK.String()))), nil
}
