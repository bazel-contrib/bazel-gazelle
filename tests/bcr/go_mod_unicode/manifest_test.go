package manifest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/runfiles"
)

func TestNonASCIIReplacementManifest(t *testing.T) {
	path, err := runfiles.Rlocation(os.Getenv("MODULE_MANIFEST"))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var modules []struct{ Path, Dir, Replace string }
	if err := json.Unmarshal(content, &modules); err != nil {
		t.Fatal(err)
	}
	for _, module := range modules {
		if module.Path != "example.org/manifestfixture" {
			continue
		}
		if !strings.HasSuffix(filepath.ToSlash(module.Replace), "/café") {
			t.Fatalf("non-ASCII replacement path was corrupted: %q", module.Replace)
		}
		content, err := os.ReadFile(filepath.Join(module.Dir, "fixture.go"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(content, []byte(`const Patched = "patched"`)) {
			t.Fatal("manifest directory does not contain the patched module source")
		}
		return
	}
	t.Fatal("patched local replacement missing from manifest")
}
