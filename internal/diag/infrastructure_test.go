package diag

import (
	"path/filepath"
	"testing"
)

func TestInfrastructureEvidence(t *testing.T) {
	s, root := newTestService(t)
	if len(s.infrastructure("")) != 0 {
		t.Fatal("empty roots exposed tools")
	}
	for path, data := range map[string]string{
		"proc/mdstat":                            "md0 : active raid1 sda1[0] sdb1[1]\n [===>...]  recovery = 34.5% (345/1000)\nmd1 : active raid1\n resync = 105%",
		"proc/diskstats":                         "8 0 sda 1 2 3 4 5 6 7 8 9 10 11",
		"proc/stat":                              "cpu  10 0 5 75 0 0 0 10 30 1",
		"proc/cpuinfo":                           "flags : vmx hypervisor sse",
		"proc/meminfo":                           "HugePages_Total: 8\nHugepagesize: 2048 kB",
		"proc/vmstat":                            "balloon_deflate 5\nballoon_inflate 9",
		"sys/devices/system/node/node1/numastat": "numa_hit 99\nnuma_miss 1\nlocal_node 99",
	} {
		writeFile(t, filepath.Join(root, path), data)
	}
	if len(s.infrastructure("")) != 7 {
		t.Fatal(s.Tools())
	}
	if s.cpuSteal()["steal_percent"] != float64(10) || s.balloonMemory()["inflate_pages_total"] != uint64(9) || s.hugepages()["page_kib"] != uint64(2048) {
		t.Fatal("counter units")
	}
	if s.numaBalance()["nodes"].([]result)[0]["miss_percent"] != float64(1) || s.diskQueue()["disks"].([]result)[0]["in_flight"] != uint64(9) {
		t.Fatal("incorrect field")
	}
	arrays := s.raidRebuild()["arrays"].([]result)
	if len(arrays) != 1 || arrays[0]["progress_percent"] != 34.5 {
		t.Fatal(arrays)
	}
	writeFile(t, filepath.Join(root, "proc/mdstat"), "md0 : active raid1")
	if _, err := s.Call(t.Context(), "get_raid_rebuild", nil); err == nil {
		t.Fatal("stale rebuild")
	}
}
