package snapshot

import (
	"strings"
	"testing"
	"time"
)

func TestStrictStatus(t *testing.T) {
	now := time.Unix(0, 0)
	const header = `{"collected_at":"1970-01-01T00:00:00Z",`
	container := `"containers":[{"id":"` + strings.Repeat("a", 64) + `","state":"running"}]}`
	for _, tc := range []struct {
		path, data string
		valid      bool
	}{
		{DockerFile, container, true},
		{StatusFile, container, false},
		{DockerFile, strings.Replace(container, "running", "anything", 1), false},
		{DockerFile, `"manager":"systemd"}`, false},
		{StatusFile, `"units":[{"state":"active","name":"abc.service"}]}`, true},
		{StatusFile, `"units":[{"state":"active","name":"/etc/passwd"}]}`, false},
		{StatusFile, `"units":[{"state":"active","name":"a","env":"secret"}]}`, false},
		{StatusFile, `"Units":[]}`, false},
		{StatusFile, `"units":[],"units":[]}`, false},
		{StatusFile, `"units":[]}{}`, false},
		{StatusFile, `"readings":{"get_gpu_amd":[{"util_percent":100}]}}`, true},
		{StatusFile, `"readings":{"get_gpu_amd":[{"util_percent":101}]}}`, false},
		{StatusFile, `"readings":{"get_gpu_amd":[{"power_w":25}]}}`, false},
		{StatusFile, `"readings":{"unknown":[{"index":1}]}}`, false},
	} {
		b := []byte(header + tc.data)
		if _, err := DecodeStatus(b, tc.path, now); (err == nil) != tc.valid {
			t.Errorf("valid=%t for %s: %v", tc.valid, b, err)
		}
		if _, err := DecodeStatus(b, tc.path, now.Add(6*time.Minute)); err == nil {
			t.Error("accepted expired data")
		}
	}
}

func TestStrictHardware(t *testing.T) {
	for _, fragment := range []string{
		`"version":1`, `"unknown":0`, `"disks":[{"device":"/dev/sda","health":"passed","temperature_c":-300}]`,
		`"sensors":[{"kind":"fan_rpm","value":-1}]`, `"cpu_usage":[{"idle_percent":120}]`,
		`"disk_io":[{"device":"sda","queue_depth":-1}]`,
	} {
		if _, err := Decode([]byte(`{"version":1,"collected_at":"1970-01-01T00:00:00Z",`+fragment+"}"), time.Unix(0, 0)); err == nil {
			t.Errorf("accepted %s", fragment)
		}
	}
}
