package oppo

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/catalog"
	"github.com/longbai/cloudphotos/internal/gallery/cli"
	"github.com/longbai/cloudphotos/internal/qr"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/spf13/cobra"
)

type App struct {
	cli.App
	browserLogin bool
	openOPPO     func(context.Context, string, bool) (webClient, error)
}

func Command(out, log io.Writer) *cobra.Command {
	return NewRoot(&App{App: cli.App{Out: out, Err: log}})
}
func NewRoot(a *App) *cobra.Command {
	a.Provider = storage.OPPO
	a.Connect = a.connect
	cmd := cli.NewRoot(&a.App)
	cmd.Short = "Read OPPO Cloud photos and videos"
	cmd.AddCommand(a.cmdOPPOAuth())
	return cmd
}
func (a *App) connect(ctx context.Context, dir string, interactive bool) (cli.Connection, error) {
	if interactive && a.browserLogin {
		fmt.Fprintln(a.Err, "Sign in to OPPO in the dedicated Chrome window and open Photos.")
	}
	open := a.openOPPO
	if open == nil {
		open = func(ctx context.Context, dir string, login bool) (webClient, error) {
			if !login {
				return Open(ctx, dir)
			}
			if !a.browserLogin {
				fmt.Fprintln(a.Err, "请先扫终端二维码，再在 Chrome 窗口完成相册授权。")
			}
			return Login(ctx, dir, a.browserLogin, func(content string) error {
				fmt.Fprintln(a.Err, "请用 OPPO 手机扫码，并在手机上确认登录")
				return qr.RenderQR(a.Err, content)
			})
		}
	}
	web, err := open(ctx, storage.ProfileDir(dir, a.Profile), interactive)
	if err != nil {
		return cli.Connection{}, apperr.Wrap(apperr.Login, err)
	}
	g := &CloudClient{webClient: web}
	conn := cli.Connection{Client: g, Account: web.Key()}
	if interactive {
		conn.Save = web.Save
	}
	return conn, nil
}
func (a *App) cmdOPPOAuth() *cobra.Command {
	cmd := &cobra.Command{Use: "auth", Short: "Manage the OPPO session"}
	var skip, skipGPS bool
	login := &cobra.Command{Use: "login", Short: "Sign in with a terminal QR code and scan the OPPO gallery", Args: cobra.NoArgs}
	a.GPSFlags(login)
	login.Flags().BoolVar(&skipGPS, "skip-gps", false, "Skip original EXIF and GPS reads")
	login.Flags().BoolVar(&a.browserLogin, "browser", false, "Sign in manually in the dedicated Chrome window")
	login.Flags().BoolVar(&skip, "skip-scan", false, "Sign in without indexing")
	status := &cobra.Command{Use: "status", Short: "Check OPPO access online", Args: cobra.NoArgs}
	logout := &cobra.Command{Use: "logout", Short: "Remove the local OPPO session and dedicated browser profile", Args: cobra.NoArgs}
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
				if err = Logout(storage.ProfileDir(dir, a.Profile)); err != nil {
					return err
				}
			} else if c == login && !skip {
				return a.RunScan(c, nil, false, false, skipGPS)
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
			fmt.Fprintln(a.Out, "OPPO", c.Name(), "OK")
			return nil
		}
		cmd.AddCommand(c)
	}
	return cmd
}
