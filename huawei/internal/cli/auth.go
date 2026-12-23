package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/longbai/cloudphotos/huawei/internal/auth"
	"github.com/longbai/cloudphotos/huawei/internal/source"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/catalog"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/qr"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/spf13/cobra"
)

func (a *App) cmdAuth() *cobra.Command {
	var opts loginOptions
	var checkRemote bool
	return a.AuthTree(func(login, status *cobra.Command) {
		login.Short = "Reuse the verified session or sign in to Huawei Cloud"
		status.Short = "Show masked login status for the current profile"
		status.Flags().BoolVar(&checkRemote, "verify", false, "Verify session validity against the cloud server")
		f := login.Flags()
		f.BoolVar(&opts.useQR, "qr", false, "Force a fresh terminal QR login even if the stored session works")
		f.BoolVar(&opts.qrPNG, "qr-png", false, "Show a temporary PNG path instead of terminal blocks for QR login")
		f.StringVar(&opts.cookie, "cookie", "", "Cookie header from your logged-in cloud.huawei.com browser session")
		f.StringVar(&opts.cookieFile, "cookie-file", "", "Read Cookie header from a file")
		f.BoolVar(&opts.fromStdin, "stdin", false, "Read Cookie header from stdin")
		f.StringVar(&opts.csrfToken, "csrf-token", "", "Optional CSRFToken header (auto-extracted from Cookie if present)")
		f.StringVar(&opts.baseURL, "base-url", auth.DefaultBaseURL, "Huawei Cloud portal origin")
		login.MarkFlagsMutuallyExclusive("qr", "cookie", "cookie-file", "stdin")
		login.MarkFlagsMutuallyExclusive("qr-png", "cookie", "cookie-file", "stdin")
	}, func(cmd *cobra.Command, cfgDir, format string, skip bool) error {
		output := map[string]any{"schema_version": model.SchemaVersion, "profile": a.Profile, "logged_in": cmd.Name() != "logout"}
		switch cmd.Name() {
		case "login":
			return a.login(cmd, cfgDir, format, opts, skip, output)
		case "logout":
			if err := auth.Delete(cfgDir, a.Profile); err != nil {
				return err
			}
			if format != "json" {
				fmt.Fprintf(a.Out, "Logged out profile %s (local catalog and backups preserved)\n", a.Profile)
			}
		case "status":
			sess, err := auth.Load(cfgDir, a.Profile)
			if err != nil {
				return err
			}
			if checkRemote {
				client := source.NewCloud(*sess, a.HTTPClient)
				defer a.persistSession(cfgDir, *sess, client)
				if _, err := client.VerifySession(cmd.Context()); err != nil {
					return err
				}
			}

			output["account"], output["base_url"], output["updated_at"] = sess.AccountLabel, sess.BaseURL, sess.UpdatedAt
			if format != "json" {
				fmt.Fprintf(a.Out, "Profile %s: logged in as %s (%s, updated %s)\n", a.Profile, sess.AccountLabel, sess.BaseURL, sess.UpdatedAt)
			}
		}
		if format == "json" {
			return a.WriteJSON(output)
		}
		return nil
	})
}

type loginOptions struct {
	cookie, cookieFile, csrfToken, baseURL string
	fromStdin, useQR, qrPNG                bool
}

func (a *App) login(cmd *cobra.Command, cfgDir, format string, o loginOptions, skipScan bool, output map[string]any) error {
	profileDir := storage.ProfileDir(cfgDir, a.Profile)
	if o.cookieFile != "" || o.fromStdin {
		var data []byte
		var err error
		if o.fromStdin {
			data, err = io.ReadAll(io.LimitReader(cmd.InOrStdin(), 1<<20))
		} else {
			data, err = os.ReadFile(o.cookieFile)
		}
		if err != nil {
			return err
		}
		o.cookie = string(data)
	}
	sess := auth.Session{BaseURL: o.baseURL, Cookie: strings.TrimSpace(o.cookie), CSRFToken: strings.TrimSpace(o.csrfToken)}
	if sess.Cookie == "" && (cmd.Flags().Changed("cookie") || cmd.Flags().Changed("cookie-file") || o.fromStdin) {
		return apperr.Usagef("empty Cookie input")
	}
	var saved *auth.Session
	if !o.useQR && !o.qrPNG && sess.Cookie == "" && sess.CSRFToken == "" {
		old, err := auth.Load(cfgDir, a.Profile)
		if err != nil && !errors.Is(err, auth.ErrNotLoggedIn) {
			return err
		}
		if err == nil && (!cmd.Flags().Changed("base-url") || strings.TrimRight(o.baseURL, "/") == old.BaseURL) {
			saved = old
			sess = *old
		}
	}
	var cloud *source.CloudClient
	var err error
	for {
		if sess.Cookie == "" {
			cookie, csrf, err := a.scanQR(cmd, profileDir, o)
			if err != nil {
				return err
			}
			sess = auth.Session{BaseURL: o.baseURL, Cookie: cookie, CSRFToken: cmp.Or(sess.CSRFToken, csrf)}
		}
		cloud, err = source.OpenSession(cmd.Context(), &sess, a.HTTPClient)
		if saved != nil && errors.Is(err, source.ErrSessionExpired) {
			saved = nil
			sess = auth.Session{}
			continue
		}
		if err != nil {
			return err
		}
		break
	}
	defer cloud.Close()
	c, err := catalog.Open(cfgDir, a.Profile, true)
	if err != nil {
		return err
	}
	defer c.Close()
	b, err := c.Binding()
	if err != nil {
		return err
	}
	key := auth.AccountHash(sess.AccountID)
	if err := a.CheckAccount(b, key); err != nil {
		return err
	}
	if saved != nil {
		current, err := auth.Load(cfgDir, a.Profile)
		if err != nil {
			return err
		}
		if *current != *saved {
			return fmt.Errorf("profile session changed during verification; retry login")
		}
		fmt.Fprintln(a.Err, "Existing Huawei Cloud session verified.")
	}
	if err := auth.Save(cfgDir, a.Profile, &sess); err != nil {
		return err
	}
	var summary any
	if !skipScan {
		fmt.Fprintln(a.Err, "Login saved. Checking cloud photos and videos...")
		if _, err := c.Bind(catalog.KindCloud, []string{key}); err != nil {
			return err
		}
		defer a.persistSession(cfgDir, sess, cloud)
		res, err := c.SyncCloud(cmd.Context(), cloud, func(n int) { fmt.Fprintf(a.Err, "Indexed %d cloud items...\n", n) })
		if err != nil {
			return fmt.Errorf("login saved, gallery sync incomplete: %w", err)
		}
		fmt.Fprintf(a.Err, "Indexed %d items (%d added).\n", res.Assets, res.Added)
		report := map[string]any{"assets": res.Assets, "scan_id": res.ScanID, "added": res.Added}
		metadata, err := a.IndexMetadata(cmd, c, cloud)
		if err != nil {
			return err
		}
		report["metadata"] = metadata
		summary = report
	}

	if format == "json" {
		output["scan"], output["account"], output["base_url"] = summary, sess.AccountLabel, sess.BaseURL
		output["session_file"] = filepath.Join(profileDir, "session.json")
		return a.WriteJSON(output)
	}
	fmt.Fprintf(a.Out, "Logged in profile %s as %s\n", a.Profile, sess.AccountLabel)
	return nil
}

func (a *App) scanQR(cmd *cobra.Command, dir string, o loginOptions) (string, string, error) {
	client := source.NewCloud(auth.Session{BaseURL: o.baseURL}, a.HTTPClient)
	defer client.Close()
	for attempt := 1; ; attempt++ {
		qs, err := client.StartQRLogin(cmd.Context())
		if err != nil {
			return "", "", err
		}
		if attempt == 1 {
			fmt.Fprintln(a.Err, "Scan this QR code with your Huawei phone (Settings -> Huawei ID -> Scan):")
		} else {
			fmt.Fprintf(a.Err, "QR code expired, refreshed (#%d). Please scan the new QR code:\n", attempt)
		}
		var path string
		if o.qrPNG {
			path, err = auth.TempQRPNG(filepath.Join(dir, "cache"), qs.QRContent)
			if err != nil {
				return "", "", err
			}
			fmt.Fprintln(a.Err, "Open QR image:", path)
		} else if err := qr.RenderQR(a.Err, qs.QRContent); err != nil {
			return "", "", err
		}
		fmt.Fprintln(a.Err, "Waiting for scan (auto-refreshes on expiry, Ctrl+C to cancel)...")
		ck, csrf, err := client.WaitQRLogin(cmd.Context(), qs, func(st source.QRStatus) {
			switch st {
			case source.QRScanned:
				fmt.Fprintln(a.Err, "QR code scanned. Please confirm login on your phone...")
			case source.QRConfirmed:
				fmt.Fprintln(a.Err, "Phone confirmation received. Verifying Huawei Cloud session...")
			}
		})
		if path != "" {
			_ = os.Remove(path)
		}
		if !errors.Is(err, source.ErrQRExpired) {
			return ck, csrf, err
		}
	}
}

// Persist only the same profile session we opened. A newer login or logout
// takes precedence over a long-running scan.
func (a *App) persistSession(dir string, previous auth.Session, c *source.CloudClient) {
	cookie, csrf := c.SessionCredentials()
	if cookie == "" || cookie == previous.Cookie && csrf == previous.CSRFToken {
		return
	}
	current, err := auth.Load(dir, a.Profile)
	if err != nil || *current != previous {
		return
	}
	current.Cookie, current.CSRFToken = cookie, csrf
	if err := auth.Save(dir, a.Profile, current); err != nil {
		fmt.Fprintln(a.Err, "warning: could not save renewed session")
		return
	}
}
