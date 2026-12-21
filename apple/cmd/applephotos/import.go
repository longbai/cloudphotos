package main

import (
	"github.com/longbai/cloudphotos/apple/importer"
	"github.com/spf13/pflag"
)

func importFlags(f *pflag.FlagSet, o *importer.Options) {
	f.BoolVar(&o.Walk, "walk", false, "recursively import media")
	f.BoolVar(&o.SplitFolder, "split-folder", false, "recreate folder hierarchy as albums")
	f.StringVar(&o.RelativeTo, "relative-to", "", "album path base")
	f.BoolVar(&o.SkipDups, "skip-dups", false, "deduplicate by SHA-256")
	f.StringVar(&o.Library, "check-library", "", "compare local originals against this library")
	f.BoolVar(&o.AutoRaw, "auto-raw", false, "pair a same-stem RAW and JPEG/HEIC")
	f.BoolVar(&o.AutoLive, "auto-live", false, "pair matching stills and MOVs")
	f.StringVar(&o.EditedSuffix, "edited-suffix", "", "pair rendered photos, movies and Live Photo edits by filename suffix")
	f.BoolVar(&o.Restore, "exportdb", false, "verify and restore a cataloged export")
	f.StringVar(&o.Sidecar, "sidecar", "", "json, xmp or auto")
	f.StringVar(&o.DateLayout, "parse-date", "", "filename date layout, e.g. 20060102_150405")
	f.StringVar(&o.FolderLayout, "parse-folder-date", "", "folder date layout")
	f.StringVar(&o.Timezone, "timezone", "", "IANA zone used while parsing dates")
	f.StringVar(&o.Resume, "resume", "", "checkpoint file")
	f.StringVar(&o.Report, "report", "", "new CSV report file")
}
