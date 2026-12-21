package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/apple/exporter"
	"github.com/spf13/pflag"
)

func processingFlags(f *pflag.FlagSet, o *exporter.Options) []string {
	existing := map[string]bool{}
	f.VisitAll(func(flag *pflag.Flag) { existing[flag.Name] = true })
	f.BoolVar(&o.UpdateErrors, "update-errors", false, "retry unresolved catalog failures")
	f.BoolVar(&o.JPEG, "convert-to-jpeg", false, "encode photos as JPEG")
	f.IntVar(&o.Quality, "jpeg-quality", 92, "JPEG quality 1-100")
	f.StringVar(&o.JPEGExt, "jpeg-ext", "jpg", "jpg or jpeg")
	f.BoolVar(&o.FixOrientation, "fix-orientation", false, "apply orientation and encode as JPEG")
	f.BoolVar(&o.Preview, "preview", false, "also export a 2048px preview")
	f.BoolVar(&o.Thumbnail, "thumbnail", false, "also export a 320px thumbnail")
	f.BoolVar(&o.PreviewIfMissing, "preview-if-missing", false, "export available preview for missing originals")
	f.BoolVar(&o.SkipBursts, "skip-bursts", false, "skip burst assets")
	f.BoolVar(&o.AAE, "export-aae", false, "include available AAE files")
	f.BoolVar(&o.Touch, "touch-file", false, "use capture time as modification time")
	f.BoolVar(&o.Hardlink, "export-as-hardlink", false, "link to local originals on the same filesystem")
	f.BoolVar(&o.OnlyNew, "only-new", false, "skip occupied names")
	f.BoolVar(&o.ForceUpdate, "force-update", false, "always write a new copy even on an identical match")
	f.BoolVar(&o.Cleanup, "cleanup", false, "remove stale unmodified catalog entries after success")
	f.BoolVar(&o.Progress, "progress", false, "print per-file progress to stderr")
	f.BoolVar(&o.ContinueOnError, "continue-on-error", false, "finish other files and return failures together")
	f.IntVar(&o.Retry, "retry", 0, "additional attempts per failed resource")
	f.DurationVar(&o.RetryWait, "retry-wait", time.Second, "delay between retries")
	f.StringVar(&o.Report, "report", "", "create a CSV report")
	f.StringVar(&o.PostCommand, "post-command", "", "program called with output path and UUID")
	f.BoolVar(&o.FinderTags, "finder-tag-keywords", false, "apply keywords as Finder tags")
	f.StringArrayVar(&o.Xattrs, "xattr-template", nil, "macOS extended attribute name=template")
	var names []string
	f.VisitAll(func(flag *pflag.Flag) {
		if !existing[flag.Name] {
			names = append(names, flag.Name)
		}
	})
	return names
}

// Configuration contains option tokens only. Never insert a subcommand or
// positional target that wasn't explicitly supplied on the command line.
func configArgs(args []string) ([]string, error) {
	var path string
	for i, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--load-config" && i+1 < len(args) {
			path = args[i+1]
		} else if strings.HasPrefix(arg, "--load-config=") {
			path = strings.TrimPrefix(arg, "--load-config=")
		}
	}
	if path == "" {
		return args, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var opts []string
	if err := json.Unmarshal(b, &opts); err != nil {
		return nil, err
	}
	for _, opt := range opts {
		name, _, ok := strings.Cut(opt, "=")
		if !ok || !strings.HasPrefix(name, "--") || name == "--" || name == "--load-config" || name == "--save-config" {
			return nil, fmt.Errorf("invalid config option %q", name)
		}
	}
	return append(opts, args...), nil
}
func saveConfig(f *pflag.FlagSet, path string) error {
	var opts []string
	f.Visit(func(v *pflag.Flag) {
		switch v.Name {
		case "load-config", "save-config", "config-only", "help", "version":
			return
		}
		vals := []string{v.Value.String()}
		if array, ok := v.Value.(pflag.SliceValue); ok {
			vals = array.GetSlice()
		}
		for _, s := range vals {
			opts = append(opts, "--"+v.Name+"="+s)
		}
	})
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(file)
	enc.SetIndent("", "  ")
	return errors.Join(enc.Encode(opts), file.Close())
}
