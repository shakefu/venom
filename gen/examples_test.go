package gen

import (
	"os"
	"path/filepath"
	"testing"
)

// TestGenerateMatchesCommittedExamples verifies generation@SourceDiscovery
// against the programs under example/: regenerating each one in a scratch
// copy reproduces its committed venom_gen.go byte for byte.
func TestGenerateMatchesCommittedExamples(t *testing.T) {
	examples, err := os.ReadDir(filepath.Join("..", "example"))
	if err != nil {
		t.Fatalf("reading example/: %v", err)
	}
	for _, ex := range examples {
		if !ex.IsDir() {
			continue
		}
		name := ex.Name()
		t.Run(name, func(t *testing.T) {
			srcDir := filepath.Join("..", "example", name)
			entries, err := os.ReadDir(srcDir)
			if err != nil {
				t.Fatalf("reading example: %v", err)
			}

			dir := t.TempDir()
			for _, entry := range entries {
				if entry.IsDir() || filepath.Ext(entry.Name()) != ".go" || entry.Name() == "venom_gen.go" {
					continue
				}
				data, err := os.ReadFile(filepath.Join(srcDir, entry.Name()))
				if err != nil {
					t.Fatalf("reading %s: %v", entry.Name(), err)
				}
				if err := os.WriteFile(filepath.Join(dir, entry.Name()), data, 0644); err != nil {
					t.Fatalf("writing %s: %v", entry.Name(), err)
				}
			}

			if err := Generate(dir); err != nil {
				t.Fatalf("Generate: %v", err)
			}
			got, err := os.ReadFile(filepath.Join(dir, "venom_gen.go"))
			if err != nil {
				t.Fatalf("reading generated file: %v", err)
			}
			want, err := os.ReadFile(filepath.Join(srcDir, "venom_gen.go"))
			if err != nil {
				t.Fatalf("reading committed file: %v", err)
			}
			if string(got) != string(want) {
				t.Errorf("regenerated output differs from committed venom_gen.go\n--- GOT ---\n%s\n--- COMMITTED ---\n%s", got, want)
			}
		})
	}
}
