package snapshot

import (
	"encoding/json"
	"testing"
	"time"
)

func TestInvalidSnapshot(t *testing.T) {
	now := time.Now()
	disk := Disk{Device: "/dev/sda", Health: "passed"}
	for _, s := range []Snapshot{
		{Version: 1, CollectedAt: now.Add(time.Hour)},
		{Version: 1, CollectedAt: now, Disks: []Disk{disk, disk}},
		{Version: 1, CollectedAt: now, Disks: []Disk{{Device: "/dev/sda", Health: "secret"}}},
		{Version: 1, CollectedAt: now, Sensors: []Sensor{{Kind: "unknown"}}},
	} {
		b, _ := json.Marshal(s)
		if _, err := Decode(b, now); err == nil {
			t.Fatal("expected rejection")
		}
	}
	if _, err := Decode(make([]byte, MaxBytes+1), now); err == nil {
		t.Fatal("oversized snapshot accepted")
	}
}

func FuzzSnapshot(f *testing.F) {
	f.Add([]byte("{}"))
	f.Fuzz(func(t *testing.T, b []byte) { _, _ = Decode(b, time.Now()) })
}
