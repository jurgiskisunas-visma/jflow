package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestEveryJplanCommandNamedInTheDocsExists(t *testing.T) {
	span := regexp.MustCompile("`[^`\n]+`")
	call := regexp.MustCompile(`\bjplan ([a-z][a-z-]*)`)
	checked := 0
	err := filepath.WalkDir("..", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "personal" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".md") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, s := range span.FindAllString(string(data), -1) {
			for _, m := range call.FindAllStringSubmatch(s, -1) {
				checked++
				if m[1] == "help" {
					continue
				}
				if !strings.Contains(usage, "jplan "+m[1]+" ") && !strings.Contains(usage, "jplan "+m[1]+"\n") && !strings.Contains(usage, "jplan "+m[1]+"  ") {
					t.Errorf("%s names `jplan %s`, which is not in jplan help", path, m[1])
				}
			}
		}
		return nil
	})
	if err != nil || checked == 0 {
		t.Fatalf("walked the docs: %v, %d calls checked", err, checked)
	}
}
