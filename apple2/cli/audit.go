package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/longbai/cloudphotos/apple2/mac"
	"github.com/longbai/cloudphotos/apple2/photos"
	"github.com/spf13/pflag"
)

func albumList(args []string, out io.Writer) error {
	f := pflag.NewFlagSet(args[0], pflag.ContinueOnError)
	active := f.Bool("active-library", false, "read the open library using optional PhotoKit APIs")
	library := f.StringP("library", "l", "", "verify system library path")
	asJSON := f.Bool("json", false, "output JSON")
	ids := f.Bool("uuid", false, "include UUIDs in JSON")
	help := f.BoolP("help", "h", false, "show usage")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if *help {
		_, err := fmt.Fprint(out, f.FlagUsages())
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected album arguments")
	}
	var bridge mac.Bridge
	defer bridge.Close()
	bridge.ActiveAlbums = *active
	if *active || *library != "" {
		_, db, err := photos.Resolve(*library)
		if err != nil {
			return err
		}
		bridge.Database = db
	}
	kind := "smart"
	if args[0] == "shared-albums" {
		kind = "shared"
	}
	albums, err := bridge.Albums(kind)
	if err != nil {
		return err
	}
	if *ids {
		return json.NewEncoder(out).Encode(albums)
	}
	counts := map[string]int{}
	for name, assets := range albums {
		counts[name] = len(assets)
	}
	return writeCounts(out, counts, *asJSON)
}

func audit(args []string, out io.Writer) error {
	f := pflag.NewFlagSet(args[0], pflag.ContinueOnError)
	asJSON := f.Bool("json", false, "output JSON")
	help := f.BoolP("help", "h", false, "show usage")
	var key string
	if args[0] == "compare" {
		f.StringVar(&key, "signature", "uuid", "uuid, sha256 or a template")
	}
	library := f.StringP("library", "l", "", "library path")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if *help {
		_, err := fmt.Fprint(out, f.FlagUsages())
		return err
	}
	if args[0] == "compare" {
		if *library != "" || f.NArg() != 2 {
			return errors.New("usage: cloudphotos apple2 compare LIB1 LIB2 [--json]")
		}
		changes, err := photos.CompareBy(f.Arg(0), f.Arg(1), signature(key))
		if err != nil {
			return err
		}
		if *asJSON {
			return json.NewEncoder(out).Encode(changes)
		}
		for _, change := range changes {
			if _, err := fmt.Fprintln(out, change.Status, change.UUID); err != nil {
				return err
			}
		}
		return nil
	}
	if f.NArg() != 0 {
		return errors.New("use --library to specify a library")
	}
	root, path, err := photos.Resolve(*library)
	if err != nil {
		return err
	}
	if args[0] == "dbversion" {
		v, err := photos.Version(path)
		if err != nil {
			return err
		}
		if *asJSON {
			return json.NewEncoder(out).Encode(v)
		}
		_, err = fmt.Fprintf(out, "uuid\t%s\nmetadata_version\t%d\nasset_table\t%s\n", v.UUID, v.Metadata, v.Table)
		return err
	}
	files, err := photos.Orphans(root, path)
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(files)
	}
	for _, file := range files {
		if _, err := fmt.Fprintln(out, file); err != nil {
			return err
		}
	}
	return nil
}

// preflight requests only the permissions required for the selected backend.
func preflight(args []string, out io.Writer) error {
	f := pflag.NewFlagSet("preflight", pflag.ContinueOnError)
	library := f.StringP("library", "l", "", "expected active library")
	native := f.Bool("photokit", false, "also check system library and PhotoKit access")
	help := f.BoolP("help", "h", false, "show options")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *help {
		_, err := fmt.Fprint(out, f.FlagUsages())
		return err
	}
	if f.NArg() != 0 {
		return errors.New("usage: preflight -l LIB [--photokit]")
	}
	_, db, err := photos.Resolve(*library)
	if err != nil {
		return err
	}
	var bridge mac.Bridge
	bridge.Database = db
	defer bridge.Close()
	return reportPreflight(out, db, *native, photos.CheckDatabase, mac.CheckLibrary, bridge.Authorize)
}

func reportPreflight(out io.Writer, db string, native bool, checkDB, checkActive func(string) error, authorize func() error) error {
	readErr := checkDB(db)
	activeErr := checkActive(db)
	result := map[string]any{"database": db, "database_readable": readErr == nil, "active": activeErr == nil, "photokit_checked": native}
	var problems []error
	if readErr != nil {
		problems = append(problems, fmt.Errorf("database: %w", readErr))
	}
	if activeErr != nil {
		problems = append(problems, fmt.Errorf("Photos.app: %w", activeErr))
	}
	if native {
		err := authorize()
		result["photokit_ready"] = err == nil
		if err != nil {
			problems = append(problems, fmt.Errorf("PhotoKit: %w", err))
		}
	}
	return errors.Join(append(problems, json.NewEncoder(out).Encode(result))...)
}
