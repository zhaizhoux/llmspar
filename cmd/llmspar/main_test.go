package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIDemoAndHTML(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"version"}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "llmspar v") {
		t.Fatalf("version failed: code=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"demo", "--format", "md"}, &out, &errBuf); code != 0 {
		t.Fatalf("demo md failed: code=%d err=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "fast-mini") || !strings.Contains(out.String(), "local-7b") {
		t.Fatalf("unexpected demo md:\n%s", out.String())
	}

	htmlPath := filepath.Join(t.TempDir(), "arena.html")
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"demo", "--format", "html", "--out", htmlPath}, &out, &errBuf); code != 0 {
		t.Fatalf("demo html failed: code=%d err=%s", code, errBuf.String())
	}
	b, err := os.ReadFile(htmlPath)
	if err != nil || !strings.Contains(string(b), "Enable Blind Arena Mode") {
		t.Fatalf("invalid html output at %s", htmlPath)
	}
}
