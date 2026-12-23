package exporter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/apple2/photos"
)

// Processing controls export hooks and bookkeeping.
type Processing struct {
	AAE, SkipBursts                                                           bool
	Hardlink, Touch, OnlyNew, ForceUpdate, Cleanup, Progress, ContinueOnError bool
	Retry                                                                     int
	RetryWait                                                                 time.Duration
	Report, PostCommand                                                       string
	FinderTags                                                                bool
	Xattrs                                                                    []string
}

func (o Options) validate() error {
	if o.Retry < 0 || o.RetryWait < 0 {
		return fmt.Errorf("invalid retry settings")
	}
	if o.Hardlink && (o.Touch || o.ExifTool || o.Download != nil || o.FinderTags || len(o.Xattrs) > 0 || o.PostCommand != "") {
		return fmt.Errorf("hard links require unmodified local files")
	}
	if o.OnlyNew && o.ForceUpdate {
		return fmt.Errorf("cannot combine --only-new and --force-update")
	}
	if (o.FinderTags || len(o.Xattrs) > 0) && runtime.GOOS != "darwin" {
		return fmt.Errorf("Finder attributes require macOS")
	}
	return nil
}

func (o Options) after(dest string, a photos.Asset) error {
	if o.Touch && !a.Date.IsZero() {
		if err := os.Chtimes(dest, a.Date, a.Date); err != nil {
			return err
		}
	}
	if o.FinderTags && len(a.Keywords) > 0 {
		// Build a binary property list using the macOS plutil tool.
		data, err := finderTags(a.Keywords)
		if err != nil {
			return err
		}
		if b, err := exec.Command("/usr/bin/xattr", "-wx", "com.apple.metadata:_kMDItemUserTags", fmt.Sprintf("%x", data), dest).CombinedOutput(); err != nil {
			return fmt.Errorf("finder tags: %w %s", err, b)
		}
	}
	for _, item := range o.Xattrs {
		k, t, ok := strings.Cut(item, "=")
		if !ok || k == "" {
			return fmt.Errorf("expected attribute=template")
		}
		value, err := RenderText(t, a)
		if err != nil {
			return err
		}
		if b, err := exec.Command("/usr/bin/xattr", "-w", k, value, dest).CombinedOutput(); err != nil {
			return fmt.Errorf("xattr: %w %s", err, b)
		}
	}
	if o.PostCommand != "" {
		cmd := exec.Command(o.PostCommand, dest, a.UUID)
		if b, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("post-command: %w %s", err, b)
		}
	}
	return nil
}

func finderTags(tags []string) ([]byte, error) {
	data, err := json.Marshal(tags)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("/usr/bin/plutil", "-convert", "binary1", "-o", "-", "-")
	cmd.Stdin = bytes.NewReader(data)
	return cmd.Output()
}
