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

func TestPatchedModuleManifest(t *testing.T) {
	path, err := runfiles.Rlocation(os.Getenv("MODULE_MANIFEST"))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var modules []struct {
		Path    string
		Dir     string
		Replace string
	}
	if err := json.Unmarshal(content, &modules); err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	for _, module := range modules {
		var source, patched string
		switch module.Path {
		case "github.com/stretchr/testify":
			source = filepath.Join("require", "require.go")
			patched = `const PatchCmdHello = "patch_cmd_hello"`
		case "example.org/manifestfixture":
			if !strings.HasSuffix(filepath.ToSlash(module.Replace), "/café") {
				t.Fatalf("non-ASCII replacement path was corrupted: %q", module.Replace)
			}
			source = "fixture.go"
			patched = `const Patched = "patched"`
		default:
			continue
		}
		content, err := os.ReadFile(filepath.Join(module.Dir, source))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(content, []byte(patched)) {
			t.Fatal("manifest directory does not contain the patched module source")
		}
		seen[module.Path] = true
	}
	if len(seen) != 2 {
		t.Fatalf("patched modules missing from manifest: found %v", seen)
	}
}
