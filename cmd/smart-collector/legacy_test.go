package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLegacySources(t *testing.T) {
	rows := upstartUnits([]byte("cron start/running, process 73\nunsafe/name start/running\njob stop/waiting\n"))
	if len(rows) != 2 || rows[0].State != "active" || rows[1].State != "inactive" {
		t.Fatal(rows)
	}
	etc := t.TempDir()
	for _, d := range []string{"init.d", "rc3.d"} {
		if err := os.Mkdir(filepath.Join(etc, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(etc, "init.d/sample"), nil, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../init.d/sample", filepath.Join(etc, "rc3.d/S10sample")); err != nil {
		t.Fatal(err)
	}
	rows = sysvUnits(etc)
	if len(rows) != 1 || rows[0].State != "unknown" || len(rows[0].Runlevels) != 1 || rows[0].Runlevels[0] != "3" {
		t.Fatal(rows)
	}
}

func TestOpenRCMarkers(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"started", "stopping"} {
		if err := os.Mkdir(filepath.Join(root, d), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("/nonexistent", filepath.Join(root, d, "daemon")); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "started", "untrusted"), nil, 0755); err != nil {
		t.Fatal(err)
	}
	rows := openRCUnits(root)
	if len(rows) != 1 || rows[0].Name != "daemon" || rows[0].State != "deactivating" {
		t.Fatal(rows)
	}
}
