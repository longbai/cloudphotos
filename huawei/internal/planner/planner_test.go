package planner_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/longbai/cloudphotos/huawei/internal/model"
	"github.com/longbai/cloudphotos/huawei/internal/planner"
)

func TestTemplateRenderAndUndated(t *testing.T) {
	r, err := planner.NewRenderer("{year}/{month}", "{stem}.{ext}")
	if err != nil {
		t.Fatal(err)
	}
	dated := &model.Asset{
		ID: "id1", Name: "IMG_001.jpg", Type: model.TypePhoto, TakenLocal: "2025-03-05T09:00:00",
		Resources: []model.Resource{
			{Role: model.RoleOriginal, Name: "IMG_001.jpg"},
			{Role: model.RoleEdited, Name: "IMG_001.jpg"},
		},
	}
	paths, missing := r.RenderAsset(dated, []*model.Resource{&dated.Resources[0], &dated.Resources[1]})
	if len(missing) != 0 {
		t.Fatalf("unexpected missing fields: %v", missing)
	}
	if paths[0] != "2025/03/IMG_001.jpg" || paths[1] != "2025/03/IMG_001_edited.jpg" {
		t.Fatalf("unexpected paths: %v", paths)
	}

	undated := &model.Asset{
		ID: "id2", Name: "no_date.jpg", Type: model.TypePhoto,
		Resources: []model.Resource{{Role: model.RoleOriginal, Name: "no_date.jpg"}},
	}
	p, miss := r.Render(undated, &undated.Resources[0])
	if p != "Undated/no_date.jpg" || len(miss) != 1 || miss[0] != "taken" {
		t.Fatalf("undated render got path=%q missing=%v", p, miss)
	}

	if _, err := planner.ParseTemplate("../escape"); err == nil {
		t.Fatal("expected .. template to fail")
	}
	if _, err := planner.ParseTemplate("/abs"); err == nil {
		t.Fatal("expected absolute template to fail")
	}
}

func TestAllocatorPreservesUnmanagedAndDisambiguates(t *testing.T) {
	dest := t.TempDir()
	existing := filepath.Join(dest, "2025", "03", "IMG_001.jpg")
	if err := os.MkdirAll(filepath.Dir(existing), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existing, []byte("user-file"), 0o644); err != nil {
		t.Fatal(err)
	}

	alloc := planner.NewAllocator(dest, nil)
	p1, renamed1 := alloc.Take("2025/03/IMG_001.jpg", "asset-a", nil)
	if !renamed1 || !strings.HasPrefix(p1, "2025/03/IMG_001__") || !strings.HasSuffix(p1, ".jpg") {
		t.Fatalf("expected renamed path avoiding unmanaged file, got %q (renamed=%v)", p1, renamed1)
	}
	p2, renamed2 := alloc.Take("2025/03/IMG_001.jpg", "asset-b", nil)
	if !renamed2 || p2 == p1 {
		t.Fatalf("expected distinct renamed path, got %q", p2)
	}
}

func TestTemplateKeyNormalizedAndSanitize(t *testing.T) {
	r1, err := planner.NewRenderer("{year}/{month}/{day}", "{stem}.{ext}")
	if err != nil {
		t.Fatal(err)
	}
	r2, err := planner.NewRenderer("{created.year}/{created.mm}/{created.dd}", "{original_name}.{ext}")
	if err != nil {
		t.Fatal(err)
	}
	if r1.Key() != r2.Key() {
		t.Fatalf("expected equivalent templates to share key: %q vs %q", r1.Key(), r2.Key())
	}
	if _, err := planner.ParseTemplate(".huaweiphotos/evil"); err == nil {
		t.Fatal("expected reserved .huaweiphotos directory to be rejected")
	}
	got := planner.SanitizeSegment(`bad<>:"|?*name. `)
	if strings.ContainsAny(got, `<>:"|?*`) || strings.HasSuffix(got, ".") || strings.HasSuffix(got, " ") {
		t.Fatalf("unexpected sanitized segment: %q", got)
	}
	long := strings.Repeat("相册", 100)
	trunc := planner.SanitizeSegment(long)
	if len(trunc) > 200 || !utf8.ValidString(trunc) {
		t.Fatalf("unexpected truncated segment: len=%d valid=%v", len(trunc), utf8.ValidString(trunc))
	}
}
