package apple

import (
	"bytes"
	"encoding/json"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"io"
	"net/http"
	"testing"
)

func TestCloudPreviewSelection(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const base = "https://cvws.icloud-content.com/"
	for _, tc := range []struct {
		name                string
		large               bool
		asset, master, want string
		requests            int
	}{
		{"thumbnail", false, "resJPEGThumbRes", "resJPEGMedRes", "resJPEGThumbRes", 1},
		{"medium", true, "resJPEGMedRes", "resJPEGFullRes", "", 2},
		{"master medium", true, "resJPEGThumbRes", "resJPEGMedRes", "resJPEGThumbRes", 1},
		{"full", true, "resJPEGFullRes", "resJPEGThumbRes", "resJPEGThumbRes", 2},
		{"thumbnail only", true, "resJPEGThumbRes", "resOriginalRes", "resJPEGThumbRes", 1},
		{"no rendition", true, "resOriginalRes", "resOriginalRes", "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			thumb := makeJPEG(t)
			rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "cvws.icloud-content.com" {
					if r.URL.String() != base+tc.want || tc.want == "" {
						t.Fatal("unexpected media request")
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(thumb))}, nil
				}
				calls++
				var req struct{ Records []struct{ RecordName string } }
				if r.URL.Path != ckPhotosPrefix+"/records/lookup" || json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Records) != 1 {
					t.Fatal("unexpected lookup")
				}
				id := req.Records[0].RecordName
				field, kind := tc.master, "CPLMaster"
				fields := map[string]any{}
				if id == "asset" {
					field, kind = tc.asset, "CPLAsset"
					fields["masterRef"] = map[string]any{"value": map[string]string{"recordName": "master"}}
				} else if id != "master" {
					t.Fatal("unexpected record")
				}
				fields[field] = map[string]any{"value": map[string]any{"downloadURL": base + field, "size": 500}}
				return jsonResp(200, nil, map[string]any{"records": []any{map[string]any{"recordName": id, "recordType": kind, "fields": fields}}}), nil
			})
			g := gallery{key: "test", media: &http.Client{Transport: rt}, session: session{CKURL: "https://ckdatabasews.icloud.com"}, http: &http.Client{Transport: rt}}
			p, err := g.Previews(t.Context(), []model.Resource{{SourceKey: "test", Locator: "asset"}}, tc.large)
			if calls != tc.requests || err != nil || len(p) != 1 || (tc.want == "") != (p[0].Err != nil) || (tc.want != "" && !bytes.Equal(p[0].Data, thumb)) {
				t.Fatalf("unexpected preview result after %d requests: %v", calls, err)
			}
		})
	}
}
