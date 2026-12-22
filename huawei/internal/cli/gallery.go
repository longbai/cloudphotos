package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/longbai/cloudphotos/huawei/internal/apperr"
	"github.com/longbai/cloudphotos/huawei/internal/auth"
	"github.com/longbai/cloudphotos/huawei/internal/catalog"
	"github.com/longbai/cloudphotos/huawei/internal/source"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/longbai/cloudphotos/oppo"
	"github.com/spf13/cobra"
)

// openGallery checks account identity before binding a scan or reading media.
func (a *App) openGallery(ctx context.Context, b *catalog.Binding, interactive bool) (source.Gallery, string, func(), error) {
	dir, err := a.configDir()
	if err != nil {
		return nil, "", nil, err
	}
	if !storage.ValidProfile(a.Profile) {
		return nil, "", nil, apperr.Usagef("invalid profile")
	}
	var g source.Gallery
	var key string
	var closeGallery func()
	var saveSession func(string) error
	if a.Provider == storage.OPPO {
		if interactive && a.browserLogin {
			fmt.Fprintln(a.Err, "Sign in to OPPO in the dedicated Chrome window and open Photos.")
		}
		open := a.openOPPO
		if open == nil {
			open = func(ctx context.Context, dir string, login bool) (source.OPPOWeb, error) {
				if !login {
					return oppo.Open(ctx, dir)
				}
				if !a.browserLogin {
					fmt.Fprintln(a.Err, "请先扫终端二维码，再在 Chrome 窗口完成相册授权。")
				}
				return oppo.Login(ctx, dir, a.browserLogin, func(content string) error {
					fmt.Fprintln(a.Err, "请用 OPPO 手机扫码，并在手机上确认登录")
					return auth.RenderQR(a.Err, content)
				})
			}
		}
		web, err := open(ctx, storage.ProfileDir(dir, a.Profile), interactive)
		if err != nil {
			return nil, "", nil, apperr.Wrap(apperr.Login, err)
		}
		g = &source.OPPO{OPPOWeb: web}
		key = web.Key()
		if interactive {
			saveSession = web.Save
		}
		closeGallery = func() { g.Close() }
	} else {
		sess, err := auth.Load(dir, a.Profile)
		if err != nil {
			return nil, "", nil, err
		}
		key = auth.AccountHash(sess.AccountID)
		client := source.NewCloud(*sess, a.HTTPClient)
		g = client
		closeGallery = func() { client.Close(); a.persistSession(dir, *sess, client) }
	}
	if b != nil && (b.Kind != catalog.KindCloud || len(b.Paths) != 1 || b.Paths[0] != key) {
		closeGallery()
		return nil, "", nil, apperr.Usagef("profile %q is bound to a different source or account; use another --profile", a.Profile)
	}
	if saveSession != nil {
		if err := saveSession(storage.ProfileDir(dir, a.Profile)); err != nil {
			closeGallery()
			return nil, "", nil, err
		}
	}
	return g, key, closeGallery, nil
}

func (a *App) cmdOPPOAuth() *cobra.Command {
	cmd := &cobra.Command{Use: "auth", Short: "Manage the OPPO session"}
	var skip, skipGPS bool
	login := &cobra.Command{Use: "login", Short: "Sign in with a terminal QR code and scan the OPPO gallery", Args: cobra.NoArgs}
	gpsFlags(login)
	login.Flags().BoolVar(&skipGPS, "skip-gps", false, "Skip original EXIF and GPS reads")
	login.Flags().BoolVar(&a.browserLogin, "browser", false, "Sign in manually in the dedicated Chrome window")
	login.Flags().BoolVar(&skip, "skip-scan", false, "Sign in without indexing")
	status := &cobra.Command{Use: "status", Short: "Check OPPO access online", Args: cobra.NoArgs}
	logout := &cobra.Command{Use: "logout", Short: "Remove the local OPPO session and dedicated browser profile", Args: cobra.NoArgs}
	for _, c := range []*cobra.Command{login, status, logout} {
		c.RunE = func(c *cobra.Command, _ []string) error {
			format, err := a.format(false)
			if err != nil {
				return err
			}
			if !storage.ValidProfile(a.Profile) {
				return apperr.Usagef("invalid profile")
			}
			if c == logout {
				dir, err := a.configDir()
				if err != nil {
					return err
				}
				if err = oppo.Logout(storage.ProfileDir(dir, a.Profile)); err != nil {
					return err
				}
			} else if c == login && !skip {
				return a.runScan(c, nil, false, false, skipGPS)
			} else {
				dir, err := a.configDir()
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
				_, _, closeGallery, err := a.openGallery(c.Context(), binding, c == login)
				if err != nil {
					return err
				}
				closeGallery()
			}
			if format == "json" {
				return a.writeJSON(map[string]any{"authenticated": c != logout, "profile": a.Profile})
			}
			fmt.Fprintln(a.Out, "OPPO", c.Name(), "OK")
			return nil
		}
		cmd.AddCommand(c)
	}
	return cmd
}
