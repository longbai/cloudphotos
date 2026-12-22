// Package auth manages per-profile Huawei Cloud web session credentials.
// Credentials are stored with 0600 permissions inside the profile directory and
// are never written to catalog.sqlite, manifest.sqlite, logs or sidecars.
package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/storage"
)

// DefaultBaseURL is the Huawei Mobile Cloud web portal origin.
const DefaultBaseURL = "https://cloud.huawei.com"

// ErrNotLoggedIn indicates the profile has no stored cloud session.
var ErrNotLoggedIn = errors.New("not logged in")

// Session stores the user-authenticated Huawei Cloud web session.
type Session struct {
	BaseURL      string `json:"base_url"`
	AccountID    string `json:"account_id"`
	AccountLabel string `json:"account_label"` // masked display label
	Cookie       string `json:"cookie"`
	CSRFToken    string `json:"csrf_token,omitempty"`
	UpdatedAt    string `json:"updated_at"`
}

func sessionPath(configDir, profile string) string {
	return filepath.Join(storage.ProfileDir(configDir, profile), "session.json")
}

// Save writes s atomically with 0600 permissions.
func Save(configDir, profile string, s *Session) error {
	if !storage.ValidProfile(profile) {
		return apperr.Usagef("invalid profile name %q", profile)
	}
	if strings.TrimSpace(s.Cookie) == "" {
		return apperr.Usagef("cookie must not be empty")
	}
	if s.BaseURL == "" {
		s.BaseURL = DefaultBaseURL
	}
	s.BaseURL = strings.TrimRight(s.BaseURL, "/")
	if s.CSRFToken == "" {
		s.CSRFToken = ExtractCSRF(s.Cookie)
	}
	s.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	dir := storage.ProfileDir(configDir, profile)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	p := sessionPath(configDir, profile)
	f, err := os.CreateTemp(dir, ".session-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Chmod(p, 0o600)
}

// Load reads the profile's stored session. Returns ErrNotLoggedIn (wrapped with exit 3) if absent.
func Load(configDir, profile string) (*Session, error) {
	if !storage.ValidProfile(profile) {
		return nil, apperr.Usagef("invalid profile name %q", profile)
	}
	b, err := os.ReadFile(sessionPath(configDir, profile))
	if os.IsNotExist(err) {
		return nil, apperr.Wrap(apperr.Login, fmt.Errorf("profile %q: %w; run 'cloudphotos huawei --profile %s auth login'", profile, ErrNotLoggedIn, profile))
	}
	if err != nil {
		return nil, err
	}
	var s Session
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, apperr.Wrap(apperr.Login, fmt.Errorf("profile %q session is corrupt; run 'cloudphotos huawei --profile %s auth login'", profile, profile))
	}
	if strings.TrimSpace(s.Cookie) == "" {
		return nil, apperr.Wrap(apperr.Login, fmt.Errorf("profile %q: %w", profile, ErrNotLoggedIn))
	}
	if s.BaseURL == "" {
		s.BaseURL = DefaultBaseURL
	}
	return &s, nil
}

// Delete removes only the stored session file, keeping catalog.sqlite and backups intact.
func Delete(configDir, profile string) error {
	if !storage.ValidProfile(profile) {
		return apperr.Usagef("invalid profile name %q", profile)
	}
	err := os.Remove(sessionPath(configDir, profile))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// ExtractCSRF prefers the web portal shareToken over the older CSRFToken cookie.
func ExtractCSRF(cookie string) string {
	var fallback string
	for _, part := range strings.Split(cookie, ";") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(kv[0]))
		if k == "sharetoken" && kv[1] != "" {
			return strings.TrimSpace(kv[1])
		}
		if k == "csrftoken" || k == "csrf_token" {
			fallback = strings.TrimSpace(kv[1])
		}
	}
	return fallback
}

// MaskAccount masks an email, phone number or user ID for safe terminal/JSON display.
func MaskAccount(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "unknown"
	}
	if i := strings.IndexByte(raw, '@'); i > 0 {
		local := []rune(raw[:i])
		if len(local) <= 2 {
			return string(local[:1]) + "***" + raw[i:]
		}
		return string(local[:2]) + "***" + raw[i:]
	}
	rs := []rune(raw)
	if len(rs) <= 4 {
		return string(rs[:1]) + "***"
	}
	return string(rs[:2]) + strings.Repeat("*", len(rs)-4) + string(rs[len(rs)-2:])
}

// AccountHash returns a stable non-reversible identifier for binding checks.
func AccountHash(accountID string) string {
	h := sha256.Sum256([]byte("huawei-cloud:" + strings.TrimSpace(accountID)))
	return hex.EncodeToString(h[:12])
}
