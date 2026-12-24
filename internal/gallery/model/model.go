// Package model holds the source-neutral data types shared by all packages.
package model

import (
	"strconv"
	"strings"
)

// SchemaVersion is written into every machine-readable output.
const SchemaVersion = 1

// Asset types.
const (
	TypePhoto = "photo"
	TypeVideo = "video"
)

// Resource roles.
const (
	RoleOriginal  = "original"
	RoleLiveVideo = "live_video"
	RoleEdited    = "edited"
	RoleRaw       = "raw"
)

// Quality markers.
const (
	QualityOriginal = "original"
	QualityEdited   = "edited"
	QualityPreview  = "preview"
	QualityUnknown  = "unknown"
)

// Asset is one logical library item (photo, video, live photo...).
type Asset struct {
	EXIF            *EXIF
	MetadataPending bool // No completed read for this asset ID. Empty tags are a completed result.
	ID              string
	Name            string // original file name of the primary resource
	Type            string
	TakenLocal      string // "2006-01-02T15:04:05" local wall clock at capture place; "" if unknown
	TakenOffset     string // "+08:00", "Z" or "" if unknown
	Latitude        *float64
	Longitude       *float64
	GPSFromListing  bool // Coordinates supplied by the listing can change independently of the file.
	Favorite        *bool
	Edited          *bool
	Live            *bool
	Screenshot      *bool
	HasRaw          *bool
	Title           *string
	Description     *string
	Keywords        []string // nil means unknown
	Persons         []string
	Places          []string
	AddressZH       string
	AddressEN       string
	CountryZH       string
	CountryEN       string
	Labels          []string
	AlbumIDs        []string
	AlbumNames      []string // Resolved when loading the snapshot.
	Resources       []Resource
	Missing         bool // seen in an earlier complete scan, absent in the current one
	SourceKey       string
}

// Resource is one physical file belonging to an asset.
type Resource struct {
	Role      string
	Name      string // file name inside the source
	Size      int64  // -1 when unknown
	SHA256    string // "" when unknown
	Quality   string
	Version   string // opaque content version; "" when unreliable
	SourceKey string
	Locator   string
}

// Ext returns the resource extension without the dot.
func (r Resource) Ext() string {
	if i := strings.LastIndexByte(r.Name, '.'); i >= 0 && i < len(r.Name)-1 {
		return r.Name[i+1:]
	}
	return ""
}

// Album is a named collection.
type Album struct {
	ID    string
	Name  string
	Count int
}

// Capabilities describes which fields and behaviours a source provides.
type Capabilities struct {
	Albums      bool `json:"albums"`
	CaptureTime bool `json:"capture_time"`
	Favorite    bool `json:"favorite"`
	Edited      bool `json:"edited"`
	Live        bool `json:"live"`
	Screenshot  bool `json:"screenshot"`
	HasRaw      bool `json:"has_raw"`
	Title       bool `json:"title"`
	Description bool `json:"description"`
	Keywords    bool `json:"keywords"`
	Persons     bool `json:"persons"`
	Places      bool `json:"places"`
	Labels      bool `json:"labels"`
	Location    bool `json:"location"`
	Digest      bool `json:"source_digest"`
	Range       bool `json:"range_read"`
	Quality     bool `json:"quality_marks"`
}

// Merge ORs two capability sets (a combined source supports a field if any part does).
func (c Capabilities) Merge(o Capabilities) Capabilities {
	return Capabilities{
		Albums: c.Albums || o.Albums, CaptureTime: c.CaptureTime || o.CaptureTime,
		Favorite: c.Favorite || o.Favorite, Edited: c.Edited || o.Edited, Live: c.Live || o.Live,
		Screenshot: c.Screenshot || o.Screenshot, HasRaw: c.HasRaw || o.HasRaw,
		Title: c.Title || o.Title, Description: c.Description || o.Description,
		Keywords: c.Keywords || o.Keywords, Persons: c.Persons || o.Persons,
		Places: c.Places || o.Places, Labels: c.Labels || o.Labels,
		Location: c.Location || o.Location,
		Digest:   c.Digest || o.Digest, Range: c.Range && o.Range, Quality: c.Quality || o.Quality,
	}
}

// Date returns "YYYY-MM-DD" or "".
func (a *Asset) Date() string {
	if len(a.TakenLocal) >= 10 {
		return a.TakenLocal[:10]
	}
	return ""
}

// Year returns the capture year or 0.
func (a *Asset) Year() int {
	if len(a.TakenLocal) < 4 {
		return 0
	}
	y, _ := strconv.Atoi(a.TakenLocal[:4])
	return y
}

// Primary returns the primary resource (original role first) or nil.
func (a *Asset) Primary() *Resource {
	for i := range a.Resources {
		if a.Resources[i].Role == RoleOriginal {
			return &a.Resources[i]
		}
	}
	if len(a.Resources) > 0 {
		return &a.Resources[0]
	}
	return nil
}

// PrimarySize returns the primary resource size or -1.
func (a *Asset) PrimarySize() int64 {
	if p := a.Primary(); p != nil {
		return p.Size
	}
	return -1
}

// Stem returns the asset name without its extension.
func (a *Asset) Stem() string {
	if i := strings.LastIndexByte(a.Name, '.'); i > 0 {
		return a.Name[:i]
	}
	return a.Name
}

// RoleOrder gives a stable ordering for roles.
func RoleOrder(role string) int {
	switch role {
	case RoleOriginal:
		return 0
	case RoleLiveVideo:
		return 1
	case RoleEdited:
		return 2
	case RoleRaw:
		return 3
	}
	return 9
}

// Bool returns a pointer to b.
func Bool(b bool) *bool { return &b }

// EXIF contains capture metadata from the original image.
type EXIF struct {
	FocalLength35mm    uint16  `json:"focal_length_35mm,omitempty"`
	DigitalZoomRatio   float64 `json:"digital_zoom_ratio,omitempty"`
	Make               string  `json:"camera_make,omitempty"`
	Model              string  `json:"camera_model,omitempty"`
	LensMake           string  `json:"lens_make,omitempty"`
	LensModel          string  `json:"lens_model,omitempty"`
	ISO                uint16  `json:"iso,omitempty"`
	FocalLength        float64 `json:"focal_length_mm,omitempty"`
	FNumber            float64 `json:"aperture,omitempty"`
	ExposureTime       float64 `json:"exposure_seconds,omitempty"`
	DateTimeOriginal   string  `json:"date_time_original,omitempty"`
	OffsetTimeOriginal string  `json:"offset_time_original,omitempty"`
}

// LocationUnknown distinguishes an unfinished read from a file with no coordinates.
func (a *Asset) LocationUnknown() bool {
	return a.MetadataPending && (a.Latitude == nil || a.Longitude == nil)
}
