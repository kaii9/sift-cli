package output

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestContractV1ExampleEnvelopes(t *testing.T) {
	dir := filepath.Join("..", "..", "contracts", "v1", "examples")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read examples dir: %v", err)
	}
	if len(entries) < 6 {
		t.Fatalf("expected at least 6 golden contract examples, found %d", len(entries))
	}
	for _, ent := range entries {
		if ent.IsDir() || filepath.Ext(ent.Name()) != ".json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, ent.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", ent.Name(), err)
		}
		var env Envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("example %s invalid JSON: %v", ent.Name(), err)
		}
		if env.SchemaVersion != 1 {
			t.Fatalf("example %s schemaVersion=%d, want 1", ent.Name(), env.SchemaVersion)
		}
		if env.Ok && env.Error != nil {
			t.Fatalf("example %s ok=true must not contain error", ent.Name())
		}
		if !env.Ok && (env.Error == nil || env.Error.Code == "" || env.Error.Message == "") {
			t.Fatalf("example %s ok=false must contain error code and message", ent.Name())
		}
	}
}
