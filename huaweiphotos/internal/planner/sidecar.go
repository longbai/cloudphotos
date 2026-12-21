package planner

import (
	"encoding/json"

	"github.com/longbai/cloudphotos/huaweiphotos/internal/model"
)

// SidecarComponent describes one exported media file of an asset.
type SidecarComponent struct {
	Role         string `json:"role"`
	OriginalName string `json:"original_name"`
	Path         string `json:"path"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
	Quality      string `json:"quality"`
}

type sidecarAlbum struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type sidecarTaken struct {
	Local  string  `json:"local"`
	Offset *string `json:"offset"`
}

type sidecarDoc struct {
	Latitude      *float64           `json:"latitude,omitempty"`
	Longitude     *float64           `json:"longitude,omitempty"`
	InferredGPS   bool               `json:"inferred_gps,omitempty"`
	SchemaVersion int                `json:"schema_version"`
	Generator     string             `json:"generator"`
	Source        map[string]string  `json:"source"`
	ID            string             `json:"id"`
	OriginalName  string             `json:"original_name"`
	Type          string             `json:"type"`
	Taken         *sidecarTaken      `json:"taken"`
	Favorite      *bool              `json:"favorite"`
	Edited        *bool              `json:"edited"`
	Live          *bool              `json:"live"`
	Screenshot    *bool              `json:"screenshot"`
	HasRaw        *bool              `json:"has_raw"`
	Title         *string            `json:"title"`
	Description   *string            `json:"description"`
	Keywords      []string           `json:"keywords"`
	Persons       []string           `json:"persons"`
	Places        []string           `json:"places"`
	Labels        []string           `json:"labels"`
	Albums        []sidecarAlbum     `json:"albums"`
	Components    []SidecarComponent `json:"components"`
}

// SidecarJSON renders the deterministic JSON sidecar of an asset. It contains no
// timestamps of the export itself so that unchanged assets produce identical bytes.
func SidecarJSON(a *model.Asset, sourceID string, albumName func(id string) string, comps []SidecarComponent) []byte {
	d := sidecarDoc{
		Latitude: a.Latitude, Longitude: a.Longitude, InferredGPS: a.InferredGPS,
		SchemaVersion: model.SchemaVersion, Generator: "huaweiphotos",
		Source: map[string]string{"id": sourceID, "key": a.SourceKey},
		ID:     a.ID, OriginalName: a.Name, Type: a.Type,
		Favorite: a.Favorite, Edited: a.Edited, Live: a.Live, Screenshot: a.Screenshot, HasRaw: a.HasRaw,
		Title: a.Title, Description: a.Description,
		Keywords: a.Keywords, Persons: a.Persons, Places: a.Places, Labels: a.Labels,
		Albums: []sidecarAlbum{}, Components: comps,
	}
	if a.TakenLocal != "" {
		t := &sidecarTaken{Local: a.TakenLocal}
		if a.TakenOffset != "" {
			off := a.TakenOffset
			t.Offset = &off
		}
		d.Taken = t
	}
	for _, id := range a.AlbumIDs {
		d.Albums = append(d.Albums, sidecarAlbum{ID: id, Name: albumName(id)})
	}
	if d.Components == nil {
		d.Components = []SidecarComponent{}
	}
	b, _ := json.MarshalIndent(d, "", "  ")
	return append(b, '\n')
}
