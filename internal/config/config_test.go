package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadOverrideAndSchema(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(cfgDir, "config.ini"), []byte("[Settings]\nupdate_mode = interval\nupdate_cron = 0 0 * * *\nopen_epg = True\n"), 0o644)
	os.WriteFile(filepath.Join(cfgDir, "user_config.ini"), []byte("[Settings]\nupdate_mode = cron\nupdate_cron = 0 6,18 * * *\nopen_epg = False\n"), 0o644)
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Get("update_mode") != "cron" || c.Bool("open_epg") {
		t.Fatalf("override not applied: mode=%s epg=%v", c.Get("update_mode"), c.Bool("open_epg"))
	}
	if c.Int("update_interval") != 12 || c.Float("min_speed") != 0.5 {
		t.Fatalf("defaults wrong")
	}
	if _, err := Validate(map[string]string{"update_mode": "cron", "update_cron": "bad"}); err == nil {
		t.Fatal("expected cron validation error")
	}
	clean, err := Validate(map[string]string{"update_mode": "cron", "update_cron": "0 6 * * *", "output_urls_limit": "8"})
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteUser(c, clean); err != nil {
		t.Fatal(err)
	}
	c2, _ := Load(dir)
	if c2.Get("update_cron") != "0 6 * * *" || c2.Int("output_urls_limit") != 8 {
		t.Fatalf("WriteUser not effective: %+v", c2.Values)
	}
}

func TestTemplateAndFinalPaths(t *testing.T) {
	dir := t.TempDir()
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.TemplateFile(); got != filepath.Join(dir, "config", "user_demo.txt") {
		t.Fatalf("template=%s", got)
	}
	if got := c.FinalTXTPath(); got != filepath.Join(dir, "output", "result.txt") {
		t.Fatalf("final=%s", got)
	}
}
