package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

func TestSMARTWhitelist(t *testing.T) {
	d := collectDisk("/dev/sda", func(path string, args ...string) ([]byte, int) {
		if path != "/usr/sbin/smartctl" || !slices.Equal(args, []string{"-j", "-H", "-A", "-n", "standby,3", "/dev/sda"}) {
			t.Fatal(path, args)
		}
		return []byte(`{"serial_number":"secret","smart_status":{"passed":false},"temperature":{"current":38},"power_on_time":{"hours":120},"ata_smart_attributes":{"table":[{"id":197,"raw":{"value":3,"string":"secret"}}]}}`), 8
	})
	b, _ := json.Marshal(d)
	if bytes.Contains(b, []byte("secret")) || d.Health != "failed" || *d.Temperature != 38 || *d.Hours != 120 || *d.Pending != 3 {
		t.Fatal(string(b))
	}
	if d := collectDisk("/dev/sda", func(string, ...string) ([]byte, int) { return nil, 3 }); d.Health != "standby" {
		t.Fatal(d)
	}
}

func TestNVMeFallback(t *testing.T) {
	d := collectDisk("/dev/nvme0n1", func(path string, args ...string) ([]byte, int) {
		if path == "/usr/sbin/smartctl" {
			return nil, -1
		}
		if path != "/usr/sbin/nvme" || !slices.Equal(args, []string{"smart-log", "--output-format=json", "/dev/nvme0n1"}) {
			t.Fatal(path, args)
		}
		return []byte(`{"temperature":303,"critical_warning":1,"avail_spare":100,"percent_used":0,"media_errors":0}`), 0
	})
	if d.Source != "nvme" || d.Health != "warning" || *d.Temperature < 29 || *d.Temperature > 30 || *d.Spare != 100 || *d.Wear != 0 || *d.MediaErrors != 0 {
		t.Fatal(d)
	}
	d, ok := parseSMART([]byte(`{"smart_status":{"passed":true},"nvme_smart_health_information_log":{"critical_warning":0,"temperature":35,"percentage_used":6,"available_spare":100,"data_units_written":941}}`), "/dev/nvme0n1")
	if !ok || d.Health != "passed" || *d.Temperature != 35 || *d.Wear != 6 || *d.Written != 941 {
		t.Fatal(d)
	}
}

func TestPublishAndSanitizeSensors(t *testing.T) {
	sensors := parseSensors([]byte(`{"secret-chip":{"Adapter":"secret","secret-label":{"fan2_input":320,"temp1_input":42,"temp2_crit":90,"in0_input":1.1,"temp3_input":null}}}`))
	if len(sensors) != 3 {
		t.Fatal(sensors)
	}
	path := filepath.Join(t.TempDir(), "smart.json")
	s := snapshot.Snapshot{Version: 1, CollectedAt: time.Now(), Sensors: sensors}
	if err := publish(path, s); err != nil {
		t.Fatal(err)
	}
	s.Version = 2
	if publish(path, s) == nil {
		t.Fatal("invalid snapshot published")
	}
	b, err := os.ReadFile(path)
	if err != nil || bytes.Contains(b, []byte("secret")) {
		t.Fatal("unexpected output")
	}
	if _, err := snapshot.Decode(b, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestCommandBounds(t *testing.T) {
	var buf output
	if _, err := buf.Write(make([]byte, 1<<20+1)); err == nil {
		t.Fatal("limit not enforced")
	}
	for _, dev := range []string{"-x", "/dev/sda1", "/dev/nvme0n1p2", "/dev/../dev/sda", "/dev/sda\n"} {
		if collect([]string{dev}) == nil {
			t.Fatal(dev)
		}
	}
}
