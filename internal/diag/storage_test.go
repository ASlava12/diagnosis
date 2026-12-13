package diag

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestKernelStorage(t *testing.T) {
	s, root := newTestService(t)
	const uuid = "11111111-2222-3333-4444-555555555555"
	for path, data := range map[string]string{
		"block/dm-3/dm/uuid": "mpath-secretwwid", "block/dm-3/slaves/sdb": "", "block/sdb/device/state": "blocked",
		"fs/btrfs/" + uuid + "/allocation/data/bytes_used": "32", "fs/btrfs/" + uuid + "/allocation/data/total_bytes": "128",
		"fs/btrfs/" + uuid + "/devinfo/2/error_stats": "read_errs 2\nextra 5",
	} {
		writeFile(t, filepath.Join(root, "sys", path), data)
	}
	for metric, want := range map[string]string{"get_btrfs_status": `"used_percent":25`, "get_multipath_status": `"scsi_state":"blocked"`} {
		v, err := s.Call(t.Context(), metric, nil)
		b, _ := json.Marshal(v)
		if err != nil || !strings.Contains(string(b), want) || strings.Contains(string(b), uuid) || strings.Contains(string(b), "secret") {
			t.Fatal(metric, err, string(b))
		}
	}
}
