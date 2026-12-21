package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/longbai/cloudphotos/huaweiphotos/internal/apperr"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/auth"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/catalog"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/model"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/source"
)

func (a *App) cmdAuth() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Manage Huawei Cloud web session credentials",
	}
	cmd.AddCommand(a.cmdAuthLogin(), a.cmdAuthStatus(), a.cmdAuthLogout())
	return cmd
}

func (a *App) cmdAuthLogin() *cobra.Command {
	var cookie, cookieFile, csrfToken, baseURL string
	var fromStdin, useQR, qrPNG, skipScan, skipGPS bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Reuse the verified session or sign in to Huawei Cloud",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmtMode, err := a.format(false)
			if err != nil {
				return err
			}
			cfgDir, err := a.configDir()
			if err != nil {
				return err
			}
			rawCookie := strings.TrimSpace(cookie)
			if cookieFile != "" {
				b, err := os.ReadFile(cookieFile)
				if err != nil {
					return err
				}
				rawCookie = strings.TrimSpace(string(b))
			} else if fromStdin {
				b, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 1<<20))
				if err != nil {
					return err
				}
				rawCookie = strings.TrimSpace(string(b))
			}

			if rawCookie == "" && (cmd.Flags().Changed("cookie") || cmd.Flags().Changed("cookie-file") || fromStdin) {
				return apperr.Usagef("empty Cookie input")
			}
			csrf := strings.TrimSpace(csrfToken)
			var verified *source.CloudUser
			var saved *auth.Session
			if !useQR && !qrPNG && rawCookie == "" && csrf == "" {
				stored, loadErr := auth.Load(cfgDir, a.Profile)
				if loadErr != nil && !errors.Is(loadErr, auth.ErrNotLoggedIn) {
					return loadErr
				}
				if loadErr == nil && (!cmd.Flags().Changed("base-url") || strings.TrimRight(baseURL, "/") == stored.BaseURL) {
					client := source.NewCloud(*stored, a.HTTPClient)
					verified, err = client.VerifySession(cmd.Context())
					if err == nil {
						saved = stored
						baseURL = stored.BaseURL
						rawCookie, csrf = client.SessionCredentials()
						fmt.Fprintln(a.Err, "Existing Huawei Cloud session verified.")
					} else if !errors.Is(err, source.ErrSessionExpired) {
						return err
					}
				}
			}
			if useQR || rawCookie == "" {
				qrClient := source.NewCloud(auth.Session{BaseURL: baseURL}, a.HTTPClient)
				var pngPath string
				defer func() {
					if pngPath != "" {
						_ = os.Remove(pngPath)
					}
				}()
				for attempt := 1; ; attempt++ {
					qs, err := qrClient.StartQRLogin(cmd.Context())
					if err != nil {
						return err
					}
					if attempt == 1 {
						fmt.Fprintln(a.Err, "Scan this QR code with your Huawei phone (Settings -> Huawei ID -> Scan):")
					} else {
						fmt.Fprintf(a.Err, "QR code expired, refreshed (#%d). Please scan the new QR code:\n", attempt)
					}
					if qrPNG {
						if pngPath != "" {
							_ = os.Remove(pngPath)
						}
						pngPath, err = auth.TempQRPNG(qs.QRContent)
						if err != nil {
							return err
						}
						fmt.Fprintln(a.Err, "Open QR image:", pngPath)
					} else if err := auth.RenderQR(a.Err, qs.QRContent); err != nil {
						return err
					}
					fmt.Fprintln(a.Err, "Waiting for scan (auto-refreshes on expiry, Ctrl+C to cancel)...")
					ck, qrCSRF, err := qrClient.WaitQRLogin(cmd.Context(), qs, func(st source.QRStatus) {
						switch st {
						case source.QRScanned:
							fmt.Fprintln(a.Err, "QR code scanned. Please confirm login on your phone...")
						case source.QRConfirmed:
							fmt.Fprintln(a.Err, "Phone confirmation received. Verifying Huawei Cloud session...")
						}
					})
					if errors.Is(err, source.ErrQRExpired) {
						continue
					}
					if err != nil {
						return err
					}
					rawCookie = ck
					if csrf == "" {
						csrf = qrCSRF
					}
					break
				}
			}

			sess := &auth.Session{
				BaseURL:   baseURL,
				Cookie:    rawCookie,
				CSRFToken: csrf,
			}
			if sess.CSRFToken == "" {
				sess.CSRFToken = auth.ExtractCSRF(sess.Cookie)
			}
			user := verified
			if user == nil {
				client := source.NewCloud(*sess, a.HTTPClient)
				user, err = client.VerifySession(cmd.Context())
				if err != nil {
					return err
				}
				sess.Cookie, sess.CSRFToken = client.SessionCredentials()
			}
			sess.AccountID = user.UserID
			sess.AccountLabel = user.AccountLabel

			// Reject silent account switching if this profile is already bound.
			c, err := catalog.Open(cfgDir, a.Profile, true)
			if err != nil {
				return err
			}
			defer c.Close()
			b, err := c.Binding()
			if err != nil {
				return err
			}
			if b != nil {
				if b.Kind != catalog.KindCloud {
					return apperr.Usagef("profile %q is bound to a %s source; use another --profile for cloud", a.Profile, b.Kind)
				}
				acctHash := auth.AccountHash(user.UserID)
				if len(b.Paths) > 0 && b.Paths[0] != acctHash {
					return apperr.Usagef("profile %q is bound to a different Huawei Cloud account; use another --profile", a.Profile)
				}
			}

			if saved != nil {
				current, err := auth.Load(cfgDir, a.Profile)
				if err != nil {
					return err
				}
				if *current != *saved {
					return fmt.Errorf("profile session changed during verification; retry login")
				}
			}
			if err := auth.Save(cfgDir, a.Profile, sess); err != nil {
				return err
			}
			// Also persist cookie to ~/.huaweicloud when using the default config dir.
			var cookieSavedPath string
			if a.ConfigDir == "" {
				if p, err := auth.SaveHomeCookie(a.Profile, sess.Cookie); err == nil {
					cookieSavedPath = p
				}
			}
			var summary any
			if !skipScan {
				fmt.Fprintln(a.Err, "Login saved. Checking cloud photos and videos...")
				if _, err := c.Bind(catalog.KindCloud, []string{auth.AccountHash(user.UserID)}); err != nil {
					return err
				}
				cloud := source.NewCloud(*sess, a.HTTPClient)
				defer cloud.Close()
				defer a.persistSession(cfgDir, *sess, cloud)
				res, err := c.SyncCloud(cmd.Context(), cloud, func(n int) { fmt.Fprintf(a.Err, "Indexed %d cloud items...\n", n) })
				if err != nil {
					return fmt.Errorf("login saved, gallery sync incomplete: %w", err)
				}
				fmt.Fprintf(a.Err, "Indexed %d items (%d added).\n", res.Assets, res.Added)
				report := map[string]any{"assets": res.Assets, "scan_id": res.ScanID, "added": res.Added}
				if !skipGPS {
					gps, err := a.fillGPS(cmd, c, cloud)
					if err != nil {
						return err
					}
					report["gps"] = gps
				}
				summary = report
			}
			if fmtMode == "json" {
				return a.writeJSON(map[string]any{
					"schema_version": model.SchemaVersion,
					"profile":        a.Profile,
					"logged_in":      true,
					"scan":           summary,
					"account":        sess.AccountLabel,
					"base_url":       sess.BaseURL,
					"cookie_file":    cookieSavedPath,
				})
			}
			if cookieSavedPath != "" {
				fmt.Fprintf(a.Out, "Logged in profile %s as %s (cookie saved to %s)\n", a.Profile, sess.AccountLabel, cookieSavedPath)
			} else {
				fmt.Fprintf(a.Out, "Logged in profile %s as %s\n", a.Profile, sess.AccountLabel)
			}
			return nil
		},
	}
	gpsFlags(cmd)
	f := cmd.Flags()
	f.BoolVar(&skipScan, "skip-scan", false, "Save the login without synchronizing the library")
	f.BoolVar(&skipGPS, "skip-gps", false, "Index cloud metadata without probing original file ranges")
	f.BoolVar(&useQR, "qr", false, "Force a fresh terminal QR login even if the stored session works")
	f.BoolVar(&qrPNG, "qr-png", false, "Show a temporary PNG path instead of terminal blocks for QR login")
	f.StringVar(&cookie, "cookie", "", "Cookie header from your logged-in cloud.huawei.com browser session")
	f.StringVar(&cookieFile, "cookie-file", "", "Read Cookie header from a file")
	f.BoolVar(&fromStdin, "stdin", false, "Read Cookie header from stdin")
	f.StringVar(&csrfToken, "csrf-token", "", "Optional CSRFToken header (auto-extracted from Cookie if present)")
	f.StringVar(&baseURL, "base-url", auth.DefaultBaseURL, "Huawei Cloud portal origin")
	cmd.MarkFlagsMutuallyExclusive("qr", "cookie", "cookie-file", "stdin")
	cmd.MarkFlagsMutuallyExclusive("qr-png", "cookie", "cookie-file", "stdin")
	return cmd
}

func (a *App) cmdAuthStatus() *cobra.Command {
	var checkRemote bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show masked login status for the current profile",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmtMode, err := a.format(false)
			if err != nil {
				return err
			}
			cfgDir, err := a.configDir()
			if err != nil {
				return err
			}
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
			if fmtMode == "json" {
				return a.writeJSON(map[string]any{
					"schema_version": model.SchemaVersion,
					"profile":        a.Profile,
					"logged_in":      true,
					"account":        sess.AccountLabel,
					"base_url":       sess.BaseURL,
					"updated_at":     sess.UpdatedAt,
				})
			}
			fmt.Fprintf(a.Out, "Profile %s: logged in as %s (%s, updated %s)\n", a.Profile, sess.AccountLabel, sess.BaseURL, sess.UpdatedAt)
			return nil
		},
	}
	cmd.Flags().BoolVar(&checkRemote, "verify", false, "Verify session validity against the cloud server")
	return cmd
}

func (a *App) cmdAuthLogout() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Remove stored cloud credentials while preserving local catalog and backups",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmtMode, err := a.format(false)
			if err != nil {
				return err
			}
			cfgDir, err := a.configDir()
			if err != nil {
				return err
			}
			if a.ConfigDir == "" {
				if sess, loadErr := auth.Load(cfgDir, a.Profile); loadErr == nil {
					if err := auth.RemoveMatchingHomeCookie(a.Profile, sess.Cookie); err != nil {
						return err
					}
				}
			}
			if err := auth.Delete(cfgDir, a.Profile); err != nil {
				return err
			}
			if fmtMode == "json" {
				return a.writeJSON(map[string]any{
					"schema_version": model.SchemaVersion,
					"profile":        a.Profile,
					"logged_in":      false,
				})
			}
			fmt.Fprintf(a.Out, "Logged out profile %s (local catalog and backups preserved)\n", a.Profile)
			return nil
		},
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
	if a.ConfigDir == "" {
		if old, err := auth.LoadHomeCookie(a.Profile); err == nil && old == previous.Cookie {
			if _, err := auth.SaveHomeCookie(a.Profile, cookie); err != nil {
				fmt.Fprintln(a.Err, "warning: could not refresh home cookie")
			}
		}
	}
}
