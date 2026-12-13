package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

func TestStorageAllowlist(t *testing.T) {
	s := snapshot.Status{Time: time.Now()}
	storageStatus(&s, func(path string, args ...string) ([]byte, int) {
		switch path {
		case snapshot.LVM:
			if args[0] != "fullreport" || args[1] != "--readonly" {
				t.Fatal(args)
			}
			return []byte(`{"report":[{"vg":[{"vg_name":"main","vg_size":"1024","vg_free":"512","vg_uuid":"secret"}],"lv":[{"lv_name":"root","vg_name":"main","lv_size":"512"}],"pv":[{"pv_name":"/dev/sda1","vg_name":"main","pv_size":"1024","pv_free":"512"},{"pv_name":"/secret","pv_size":"20","pv_free":"30"}]}]}`), 0
		case snapshot.Zpool:
			if strings.Join(args, " ") != "status -p" {
				t.Fatal(args)
			}
			return []byte("pool: pool0\nconfig:\n NAME STATE READ WRITE CKSUM\n pool0 DEGRADED 0 1 4\n  sda ONLINE 0 0 0\n  /secret FAULTED 0 1 4\nerrors: secret\n"), 0
		default:
			t.Fatal("unexpected utility")
		}
		return nil, -1
	})
	b, err := json.Marshal(s)
	if err != nil || len(s.Volumes) != 3 || len(s.Vdevs) != 3 || strings.Contains(string(b), "secret") || s.Vdevs[1].Device != "sda" || s.Vdevs[2].Checksum != 4 {
		t.Fatal(string(b))
	}
	if _, err := snapshot.DecodeStatus(b, snapshot.StatusFile, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.Vdevs[0].State = "anything"
	b, _ = json.Marshal(s)
	if _, err := snapshot.DecodeStatus(b, snapshot.StatusFile, time.Now()); err == nil {
		t.Fatal("invalid pool state accepted")
	}
}
