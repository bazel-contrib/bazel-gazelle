package manifest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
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
		Path string
		Dir  string
	}
	if err := json.Unmarshal(content, &modules); err != nil {
		t.Fatal(err)
	}
	for _, module := range modules {
		if module.Path != "github.com/stretchr/testify" {
			continue
		}
		content, err := os.ReadFile(filepath.Join(module.Dir, "require", "require.go"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(content, []byte(`const PatchCmdHello = "patch_cmd_hello"`)) {
			t.Fatal("manifest directory does not contain the patched module source")
		}
		return
	}
	t.Fatal("patched module missing from manifest")
}
