package mac

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPhotoKitBuild(t *testing.T) {
	t.Setenv("CLANG_MODULE_CACHE_PATH", t.TempDir())
	var b Bridge
	defer b.Close()
	if _, err := b.run("check"); err != nil {
		t.Fatal(err)
	}
	dir := b.dir
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("temporary directory not removed")
	}
}

// Run the embedded JXA script in the real interpreter with an in-memory app.
// Refuse to run if the production Application constructor wasn't replaced.
func TestAutomation(t *testing.T) {
	mock := `
 const item = { id: () => 'AA/L0/001', exists: () => true }
 const app = {
   mediaItems:{byId:(id)=>item},
   albums:{whose:({name})=>()=>name==='Trip'?[item]:[]},
   selection:()=>[item],
   make:()=>({}), add:()=>{}, import:()=>[item],
   activate:()=>{}, spotlight:()=>{}
 }
 `
	code := strings.Replace(script, "const app = Application('com.apple.Photos')", mock, 1)
	if strings.Contains(code, "Application(") || code == script {
		t.Fatal("unsafe mock")
	}
	for _, payload := range []string{
		`{"action":"import","files":["/tmp/fixture.jpg"],"album":"new"}`,
		`{"action":"batch-edit","ids":["AA"],"title":"中文","favorite":false,"keywords":["a","b"],"album":"test"}`,
		`{"action":"show","ids":["AA"]}`,
		`{"action":"show","container":"album","folders":["Trip"]}`,
		`{"action":"inspect"}`,
	} {
		data, err := execute([]byte(payload), "/usr/bin/osascript", "-l", "JavaScript", "-e", code)
		if err != nil || string(bytes.TrimSpace(data)) != `["AA"]` && !(strings.Contains(payload, "container") && string(bytes.TrimSpace(data)) == `["AA/L0/001"]`) {
			t.Fatal(err, string(data))
		}
	}
}

func TestBookmarkRoundTrip(t *testing.T) {
	t.Setenv("CLANG_MODULE_CACHE_PATH", t.TempDir())
	dir := t.TempDir()
	file := filepath.Join(dir, "测试 image.jpg")
	packet := filepath.Join(dir, "data.bookmark")
	if err := os.WriteFile(file, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := execute(nil, "/usr/bin/swift", "-e", `import Foundation
 let url = URL(fileURLWithPath: CommandLine.arguments[1])
 try url.bookmarkData().write(to: URL(fileURLWithPath:CommandLine.arguments[2]))`, file, packet)
	if err != nil {
		t.Fatal(err)
	}
	var bridge Bridge
	defer bridge.Close()
	result, err := bridge.run("reference", packet)
	if err != nil {
		t.Fatal(err)
	}
	path, err := stageReference(dir, strings.TrimSuffix(string(result), "\n"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "test" {
		t.Fatal(err, string(data))
	}
}
