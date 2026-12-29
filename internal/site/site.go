// Package site renders the static GitHub Pages output.
package site

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

//go:embed all:web
var webFS embed.FS

// Generate copies the embedded frontend into outDir and places the
// predictions payload at outDir/data.json.
func Generate(outDir string, predictionsJSON []byte) error {
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		return err
	}
	err = fs.WalkDir(sub, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(outDir, path)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		body, err := fs.ReadFile(sub, path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, body, 0o644)
	})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "data.json"), predictionsJSON, 0o644); err != nil {
		return err
	}
	fmt.Printf("site: generated %s\n", outDir)
	return nil
}
