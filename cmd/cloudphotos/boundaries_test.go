package main

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Inspect imports directly so platform-specific files and opt-in tests
// cannot silently introduce a dependency on a different provider.
func TestProviderBoundaries(t *testing.T) {
	const module = "github.com/longbai/cloudphotos/"
	providers := []string{"apple", "apple2", "baidu", "huawei", "oppo", "xiaomi"}
	for _, root := range append(providers, "internal", "gps2city") {
		err := filepath.WalkDir(filepath.Join("..", "..", root), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "tmp" || d.Name() == "vendor" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, imp := range f.Imports {
				name, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					return err
				}
				rel, ok := strings.CutPrefix(name, module)
				if !ok {
					continue
				}
				target, _, _ := strings.Cut(rel, "/")
				for _, provider := range providers {
					if target == provider && root != provider {
						t.Errorf("%s imports %s, move shared logic to a common package", path, name)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
