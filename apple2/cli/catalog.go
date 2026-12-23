package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/longbai/cloudphotos/apple2/exporter"
	"github.com/spf13/pflag"
)

func exportDB(args []string, out io.Writer) error {
	f := pflag.NewFlagSet("exportdb", pflag.ContinueOnError)
	asJSON := f.Bool("json", false, "output JSON")
	help := f.BoolP("help", "h", false, "show usage")
	if err := f.Parse(args); err != nil {
		return err
	}
	const usage = "usage: cloudphotos apple2 exportdb list|verify|history|errors DEST [--json]"
	if *help {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	if f.NArg() == 2 && (f.Arg(0) == "history" || f.Arg(0) == "errors") {
		events := []exporter.Event{}
		err := exporter.History(f.Arg(1), f.Arg(0) == "errors", func(e exporter.Event) error {
			if *asJSON {
				events = append(events, e)
				return nil
			}
			_, err := fmt.Fprintln(out, e.Run, e.UUID, e.Resource, e.Status, e.Path, e.Error)
			return err
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return json.NewEncoder(out).Encode(events)
		}
		return nil
	}
	if f.NArg() != 2 || f.Arg(0) != "list" && f.Arg(0) != "verify" {
		return errors.New(usage)
	}
	records := []exporter.Record{}
	err := exporter.Catalog(f.Arg(1), f.Arg(0) == "verify", func(r exporter.Record) error {
		if *asJSON {
			records = append(records, r)
			return nil
		}
		_, err := fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\n", r.Path, r.UUID, r.Kind, r.SHA256, r.Status)
		return err
	})
	if *asJSON {
		err = errors.Join(err, json.NewEncoder(out).Encode(records))
	}
	return err
}
