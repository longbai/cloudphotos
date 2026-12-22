package oppo

import (
	"context"
	"fmt"
	"io"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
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
	cmd.AddCommand(a.AuthCommand(func(login *cobra.Command) {
		login.Short = "Sign in with a terminal QR code and scan the OPPO gallery"
		login.Flags().BoolVar(&a.browserLogin, "browser", false, "Sign in manually in the dedicated Chrome window")
	}, Logout))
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
				fmt.Fprintln(a.Err, "Scan the terminal QR code first, then finish Photos authorization in the Chrome window.")
			}
			return Login(ctx, dir, a.browserLogin, func(content string) error {
				fmt.Fprintln(a.Err, "Scan the QR code below with your OPPO phone and confirm sign-in:")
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
