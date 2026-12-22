// Package cli implements the indexed gallery Cobra command tree.
package cli

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/longbai/cloudphotos/huawei/internal/apperr"
	"github.com/longbai/cloudphotos/huawei/internal/catalog"
	"github.com/longbai/cloudphotos/huawei/internal/model"
	"github.com/longbai/cloudphotos/huawei/internal/source"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/spf13/cobra"
)

// App holds global CLI options and I/O streams (injectable for tests).
type App struct {
	Provider      storage.Provider
	browserLogin  bool
	openOPPO      func(context.Context, string, bool) (source.OPPOWeb, error)
	AddressFile   string
	addressFilter string
	Profile       string
	ConfigDir     string
	Format        string
	JSONFlag      bool
	Out           io.Writer
	Err           io.Writer
	HTTPClient    *http.Client
}

// NewRoot builds the root command wired to app.
func NewRoot(app *App) *cobra.Command {
	if app.Out == nil {
		app.Out = os.Stdout
	}
	if app.Err == nil {
		app.Err = os.Stderr
	}
	if app.Provider == "" {
		app.Provider = storage.Huawei
	}
	cmd := &cobra.Command{
		Use:           string(app.Provider),
		Short:         "Search, organize, compare and back up Huawei Photos libraries",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	if app.Provider == storage.OPPO {
		cmd.Short = "Read OPPO Cloud photos and videos"
		cmd.AddCommand(app.cmdOPPOAuth())
	} else {
		cmd.AddCommand(app.cmdAuth())
	}
	pf := cmd.PersistentFlags()
	file := ""
	if app.Provider == storage.Huawei {
		file = os.Getenv("HUAWEIPHOTOS_ADDRESS_FILE")
	}
	pf.StringVar(&app.AddressFile, "address-file", file, "Local GeoNames ZIP or CSV for first initialization")
	pf.StringVar(&app.Profile, "profile", "default", "Profile name")
	pf.StringVar(&app.ConfigDir, "config-dir", "", "Override configuration directory")
	pf.StringVar(&app.Format, "format", "text", "Output format: text, json, jsonl, csv")
	pf.BoolVar(&app.JSONFlag, "json", false, "Shorthand for --format json")

	cmd.AddCommand(
		app.cmdAddress(),
		app.cmdList(),
		app.cmdScan(),
		app.cmdImport(),
		app.cmdInfo(),
		app.cmdAlbums(),
		app.cmdFacet("keywords", "List keywords and asset counts", func(c model.Capabilities) bool { return c.Keywords }, func(a *model.Asset) []string { return a.Keywords }),
		app.cmdFacet("persons", "List persons and asset counts", func(c model.Capabilities) bool { return c.Persons }, func(a *model.Asset) []string { return a.Persons }),
		app.cmdFacet("places", "List places and asset counts", func(c model.Capabilities) bool { return c.Places }, func(a *model.Asset) []string { return a.Places }),
		app.cmdFacet("labels", "List labels and asset counts", func(c model.Capabilities) bool { return c.Labels }, func(a *model.Asset) []string { return a.Labels }),
		app.cmdQuery(),
		app.cmdThumb(),
		app.cmdUUID(),
		app.cmdTemplate(),
		app.cmdExport(),
		app.cmdVerify(),
		app.cmdCompare(),
		app.cmdBackup("exportdb"),
		app.cmdBackup("orphans"),
	)
	if app.Provider == storage.Huawei {
		cmd.AddCommand(app.cmdEdit("edit", "Edit metadata and albums"),
			app.cmdEdit("timewarp", "Adjust capture timestamps"),
			app.cmdEdit("add-locations", "Estimate missing GPS from nearby capture times"),
			app.cmdEdit("sync", "Copy metadata from unique SHA-256 matches in another profile"),
		)
	}
	return cmd
}

func (a *App) configDir() (string, error) {
	if a.ConfigDir != "" {
		return filepath.Abs(a.ConfigDir)
	}
	if a.Provider == "" {
		return storage.Huawei.Dir()
	}
	return a.Provider.Dir()
}

func (a *App) format(listAllowed bool) (string, error) {
	f := strings.ToLower(strings.TrimSpace(a.Format))
	if a.JSONFlag {
		if f != "" && f != "text" && f != "json" {
			return "", apperr.Usagef("--json conflicts with --format %s", f)
		}
		f = "json"
	}
	switch f {
	case "", "text":
		return "text", nil
	case "json":
		return "json", nil
	case "jsonl", "csv":
		if !listAllowed {
			return "", apperr.Usagef("--format %s is only supported by list commands", f)
		}
		return f, nil
	default:
		return "", apperr.Usagef("unsupported --format %q", f)
	}
}

func (a *App) openCatalog(create bool) (*catalog.Catalog, error) {
	dir, err := a.configDir()
	if err != nil {
		return nil, err
	}
	c, err := catalog.Open(dir, a.Profile, create)
	if errors.Is(err, catalog.ErrNoProfile) {
		return nil, apperr.New(apperr.Runtime, "profile %q has not been scanned yet; run 'cloudphotos %s scan' first", a.Profile, a.Provider)
	}
	return c, err
}

func (a *App) loadSnapshot() (*catalog.Catalog, *catalog.Binding, *catalog.Snapshot, error) {
	c, err := a.openCatalog(false)
	if err != nil {
		return nil, nil, nil, err
	}
	b, err := c.Binding()
	if err != nil {
		c.Close()
		return nil, nil, nil, err
	}
	snap, err := c.LoadAddress(a.addressFilter)
	if err != nil {
		c.Close()
		return nil, nil, nil, err
	}
	if snap == nil {
		c.Close()
		return nil, nil, nil, apperr.New(apperr.Runtime, "profile %q has no completed scan snapshot yet; run 'cloudphotos %s scan' first", a.Profile, a.Provider)
	}
	return c, b, snap, nil
}

func (a *App) writeJSON(v any) error {
	enc := json.NewEncoder(a.Out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func (a *App) writeJSONL(rows []any) error {
	enc := json.NewEncoder(a.Out)
	enc.SetEscapeHTML(false)
	for _, r := range rows {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) writeCSV(header []string, rows [][]string) error {
	w := csv.NewWriter(a.Out)
	if err := w.Write(header); err != nil {
		return err
	}
	for _, r := range rows {
		if err := w.Write(r); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func (a *App) newTabWriter() *tabwriter.Writer {
	return tabwriter.NewWriter(a.Out, 0, 2, 2, ' ', 0)
}
