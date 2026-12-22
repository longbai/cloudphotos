package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/longbai/cloudphotos/gps2city"
	"github.com/longbai/cloudphotos/huawei/internal/apperr"
	"github.com/longbai/cloudphotos/huawei/internal/catalog"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/spf13/cobra"
)

func (a *App) addressPath() (string, error) {
	if a.ConfigDir == "" {
		// Honor previously configured databases without requiring a CLI flag.
		if path := os.Getenv("HUAWEIPHOTOS_ADDRESS_DB"); path != "" && a.Provider != storage.OPPO {
			return filepath.Abs(path)
		}
		if os.Getenv("GPS2CITY_DB") != "" {
			return gps2city.DefaultPath()
		}
		return storage.AddressDB()
	}
	dir, err := a.configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "addresses.sqlite"), nil
}

func (a *App) initAddresses(cmd *cobra.Command, db string) (int, error) {
	root, err := a.configDir()
	if err != nil {
		return 0, err
	}
	return gps2city.InitializeWithCache(cmd.Context(), db, a.AddressFile, filepath.Join(root, "cache"))
}

func (a *App) openBook(cmd *cobra.Command) (*gps2city.Book, error) {
	path, err := a.addressPath()
	if err != nil {
		return nil, err
	}
	if _, err = os.Stat(path); os.IsNotExist(err) {
		fmt.Fprintln(a.Err, "Initializing shared address database...", path)
		if _, err = a.initAddresses(cmd, path); err != nil {
			return nil, err
		}
	}
	return gps2city.Open(path)
}

func (a *App) lookup(cmd *cobra.Command, name string) ([]gps2city.Place, error) {
	book, err := a.openBook(cmd)
	if err != nil {
		return nil, err
	}
	defer book.Close()
	matches, err := book.Lookup(name)
	if err == nil && len(matches) == 0 {
		return nil, apperr.Usagef("no coordinates for %q in the address database", name)
	}
	return matches, err
}

func (a *App) cmdAddress() *cobra.Command {
	root := &cobra.Command{Use: "address", Short: "Manage a shared offline address database"}
	for _, spec := range []struct {
		use, short string
		args       cobra.PositionalArgs
	}{
		{"init [FILE]", "Initialize from a local CSV or GeoNames ZIP, otherwise download global cities", cobra.MaximumNArgs(1)},
		{"import FILE", "Merge CSV or GeoNames ZIP and refresh this profile", cobra.ExactArgs(1)},
		{"refresh", "Reindex existing GPS without a cloud session", cobra.NoArgs},
	} {
		root.AddCommand(&cobra.Command{Use: spec.use, Short: spec.short, Args: spec.args, RunE: func(cmd *cobra.Command, args []string) error {
			format, err := a.format(false)
			if err != nil {
				return err
			}
			db, err := a.addressPath()
			if err != nil {
				return err
			}
			if len(args) > 0 {
				a.AddressFile = args[0]
			}
			n := 0
			switch cmd.Name() {
			case "init":
				n, err = a.initAddresses(cmd, db)
			case "import":
				n, err = gps2city.ImportFile(db, a.AddressFile)
			}
			if err != nil {
				return err
			}
			book, err := a.openBook(cmd)
			if err != nil {
				return err
			}
			defer book.Close()
			dir, err := a.configDir()
			if err != nil {
				return err
			}
			c, err := catalog.Open(dir, a.Profile, false)
			indexed := 0
			if err == nil {
				defer c.Close()
				indexed, err = c.IndexAddresses(cmd.Context(), book)
			} else if errors.Is(err, catalog.ErrNoProfile) && cmd.Name() != "refresh" {
				err = nil
			}
			if err != nil {
				return err
			}
			if format == "json" {
				return a.writeJSON(map[string]any{"database": db, "imported": n, "indexed_coordinates": indexed})
			}
			fmt.Fprintf(a.Out, "%s\nImported %d records, indexed %d coordinates.\n", db, n, indexed)
			return nil
		}})
	}
	root.AddCommand(&cobra.Command{Use: "lookup NAME", Short: "Look up coordinates by name or alias", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		format, err := a.format(false)
		if err != nil {
			return err
		}
		matches, err := a.lookup(cmd, args[0])
		if err != nil {
			return err
		}
		if format == "json" {
			return a.writeJSON(matches)
		}
		for _, p := range matches {
			fmt.Fprintf(a.Out, "%f,%f\t%s\t%s\t%s\n", p.Lat, p.Lon, p.Country, p.ZH, p.EN)
		}
		return nil
	}})
	root.AddCommand(&cobra.Command{
		Use: "reverse LAT,LON", Short: "Find the nearest indexed place and Chinese administrative district", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := a.format(false)
			if err != nil {
				return err
			}
			lat, lon, err := parsePosition(args[0])
			if err != nil {
				return err
			}
			book, err := a.openBook(cmd)
			if err != nil {
				return err
			}
			defer book.Close()
			p, err := book.Reverse(lat, lon)
			if err != nil {
				return err
			}
			district := gps2city.Address(lat, lon)
			if p == nil && district == "" {
				return apperr.Usagef("no place within the indexed coverage")
			}
			var zh, en string
			if p != nil {
				zh, en = p.Countries()
			}
			if format == "json" {
				return a.writeJSON(map[string]any{"place": p, "district": district, "country_zh": zh, "country_en": en})
			}
			if district != "" {
				fmt.Fprintln(a.Out, district)
			}
			if p != nil {
				fmt.Fprintf(a.Out, "%s\t%s\t%s\t%s\t%.2f km\n", zh, p.ZH, en, p.EN, gps2city.DistanceKM(lat, lon, p.Lat, p.Lon))
			}
			return nil
		}})
	return root
}
