package diag

import (
	"encoding/json"
	"github.com/ASlava12/diagnosis/internal/snapshot"
	"testing"
)

func TestSelectDisk(t *testing.T) {
	disks := []snapshot.Disk{{Device: "/dev/sda", Health: "passed"}, {Device: "/dev/sdb", Health: "standby"}}
	for _, name := range []string{"", "/dev/sda", "/dev/sdb"} {
		out, err := selectDisk(disks, sampleInfo{Stale: true, Age: 1801}, name)
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		b, err := json.Marshal(out)
		if err != nil || json.Unmarshal(b, &result) != nil || result["available"] != (name != "/dev/sdb") || result["stale"] != true || result["age_seconds"] != float64(1801) {
			t.Fatal(string(b))
		}
		if name != "" && result["device"] != name {
			t.Fatal(result)
		}
	}
	if _, err := selectDisk(disks, sampleInfo{}, "/dev/sdc"); err == nil {
		t.Fatal("unknown device")
	}
}
