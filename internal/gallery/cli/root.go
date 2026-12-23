// Package cli implements the indexed gallery Cobra command tree.
package cli

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/catalog"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/spf13/cobra"
)

// App holds global CLI options and I/O streams (injectable for tests).
type App struct {
	Provider      storage.Provider
	Connect       Connector
	WorkerEnv     string
	CloudOnly     bool // Only the provider’s own cloud albums may be indexed.
	AddressFile   string
	addressFilter string
	Profile       string
	ConfigDir     string
	Format        string
	JSONFlag      bool
	Out           io.Writer
	Err           io.Writer
}

// NewRoot builds the root command wired to app.
func NewRoot(app *App) *cobra.Command {
	if app.Out == nil {
		app.Out = os.Stdout
	}
	if app.Err == nil {
		app.Err = os.Stderr
	}
	cmd := &cobra.Command{
		Use:           string(app.Provider),
		Short:         "Search, compare and back up photo libraries",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	cmd.Args = cobra.NoArgs
	cmd.RunE = func(c *cobra.Command, args []string) error { return c.Help() }
	pf := cmd.PersistentFlags()
	pf.StringVar(&app.AddressFile, "address-file", app.AddressFile, "Local GeoNames ZIP or CSV for first initialization")
	pf.StringVar(&app.Profile, "profile", "default", "Local profile for this provider (session, catalog and preview cache)")
	pf.StringVar(&app.ConfigDir, "config-dir", "", "Override configuration directory")
	pf.StringVar(&app.Format, "format", "text", "Output format: text, json, jsonl, csv")
	pf.BoolVar(&app.JSONFlag, "json", false, "Shorthand for --format json")

	cmd.AddCommand(
		app.cmdAddress(),
		app.cmdList(),
		app.cmdScan(),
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
	if !app.CloudOnly {
		cmd.AddCommand(app.cmdImport())
	}
	return cmd
}

func (a *App) ConfigPath() (string, error) {
	if a.ConfigDir != "" {
		return filepath.Abs(a.ConfigDir)
	}
	return a.Provider.Dir()
}

func (a *App) OutputFormat(listAllowed bool) (string, error) {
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
	dir, err := a.ConfigPath()
	if err != nil {
		return nil, err
	}
	c, err := catalog.Open(dir, a.Profile, create)
	if errors.Is(err, catalog.ErrNoProfile) {
		return nil, apperr.New(apperr.Runtime, "profile %q has not been scanned yet; run 'cloudphotos %s --profile %s scan' first", a.Profile, a.Provider, a.Profile)
	}
	return c, err
}

func (a *App) loadSnapshot(cmd *cobra.Command) (*catalog.Catalog, *catalog.Binding, *catalog.Snapshot, error) {
	c, err := a.openCatalog(false)
	if err != nil {
		return nil, nil, nil, err
	}
	b, err := c.Binding()
	if err != nil {
		c.Close()
		return nil, nil, nil, err
	}
	if a.CloudOnly && b != nil && b.Kind == catalog.KindOffline {
		c.Close()
		return nil, nil, nil, apperr.Usagef("only cloud albums are supported")
	}
	localOnly, _ := cmd.Flags().GetBool("local-only")
	if b != nil && b.Kind == catalog.KindCloud && !localOnly {
		if err := a.refresh(cmd, c, b); err != nil {
			code := apperr.Code(err)
			if cmd.Context().Err() != nil || code == apperr.Usage || code == apperr.Mismatch {
				c.Close()
				return nil, nil, nil, err
			}
			active, readErr := c.Active()
			if readErr != nil || active == nil {
				c.Close()
				return nil, nil, nil, err
			}
			fmt.Fprintf(a.Err, "warning: refresh incomplete, using saved index: %v\n", err)
		}
	}
	snap, err := c.LoadAddress(a.addressFilter)
	if err != nil {
		c.Close()
		return nil, nil, nil, err
	}
	if snap == nil {
		c.Close()
		return nil, nil, nil, apperr.New(apperr.Runtime, "profile %q has no completed scan snapshot yet; run 'cloudphotos %s --profile %s scan' first", a.Profile, a.Provider, a.Profile)
	}
	return c, b, snap, nil
}

func (a *App) WriteJSON(v any) error {
	enc := json.NewEncoder(a.Out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func writeJSONL[T any](a *App, rows []T) error {
	enc := json.NewEncoder(a.Out)
	enc.SetEscapeHTML(false)
	for _, r := range rows {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return nil
}

// writeRows streams records without retaining a second copy of the result.
func writeRows[T any](a *App, mode string, header []string, items []T, fields func(T) []string) error {
	if mode == "jsonl" {
		return writeJSONL(a, items)
	}
	if mode == "csv" {
		w := csv.NewWriter(a.Out)
		if err := w.Write(header); err != nil {
			return err
		}
		for _, item := range items {
			if err := w.Write(fields(item)); err != nil {
				return err
			}
		}
		w.Flush()
		return w.Error()
	}
	if len(items) == 0 {
		return nil
	}
	w := a.newTabWriter()
	fmt.Fprintln(w, strings.ToUpper(strings.Join(header, "\t")))
	for _, item := range items {
		fmt.Fprintln(w, strings.Join(fields(item), "\t"))
	}
	return w.Flush()
}

func (a *App) newTabWriter() *tabwriter.Writer {
	return tabwriter.NewWriter(a.Out, 0, 2, 2, ' ', 0)
}
