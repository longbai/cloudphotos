package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/longbai/cloudphotos/apple2/mac"
	"github.com/spf13/pflag"
)

var uuidPattern = regexp.MustCompile("(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")

func showItem(args []string, out io.Writer) error {
	r := mac.Request{Action: "show"}
	f := pflag.NewFlagSet("show", pflag.ContinueOnError)
	f.SetOutput(out)
	dry := f.Bool("dry-run", false, "preview without opening Photos")
	help := f.BoolP("help", "h", false, "show command options")
	f.StringArrayVar(&r.IDs, "uuid", nil, "asset UUID")
	var album, folder string
	f.StringVar(&album, "album", "", "album name or folder/album path")
	f.StringVar(&folder, "folder", "", "folder path")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *help {
		_, err := fmt.Fprint(out, "cloudphotos apple2 show [UUID | --album PATH | --folder PATH]\n", f.FlagUsages())
		return err
	}
	if album != "" || folder != "" {
		if len(r.IDs)+f.NArg() != 0 || album != "" && folder != "" {
			return errors.New("choose one album, folder or UUID")
		}
		r.Container = "album"
		if folder != "" {
			r.Container = "folder"
			album = folder
		}
		r.Folders = strings.Split(album, "/")
		for _, name := range r.Folders {
			if name == "" {
				return errors.New("empty path component")
			}
		}
	}
	if r.Container == "" {
		r.IDs = append(r.IDs, f.Args()...)
		if len(r.IDs) != 1 || !uuidPattern.MatchString(r.IDs[0]) {
			return errors.New("show requires one valid UUID")
		}
		r.IDs[0] = strings.ToUpper(r.IDs[0])
	}
	if *dry {
		return json.NewEncoder(out).Encode(r)
	}
	ids, err := mac.Apply(r)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(ids)
}
