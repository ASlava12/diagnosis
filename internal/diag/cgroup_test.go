package diag

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestDockerControllers(t *testing.T) {
	for _, driver := range []string{"docker", "system.slice"} {
		t.Run(driver, func(t *testing.T) {
			s, _ := newTestService(t)
			id := strings.Repeat("a", 64)
			name := id
			if driver == "system.slice" {
				name = "docker-" + name + ".scope"
			}
			put := func(controller, key, value string) {
				writeFile(t, filepath.Join(s.BaseSys, "fs/cgroup", controller, driver, name, key), value)
			}
			put("cpu,cpuacct", "cpuacct.usage", "45000")
			put("cpu,cpuacct", "cpu.stat", "throttled_time 123000")
			put("cpu,cpuacct", "cpu.cfs_quota_us", "-1")
			put("cpu,cpuacct", "cpu.cfs_period_us", "100000")
			put("memory", "memory.limit_in_bytes", "9223372036854771712")
			put("memory", "memory.usage_in_bytes", "4096")
			put("memory", "memory.oom_control", "oom_kill 4")
			put("blkio", "blkio.throttle.io_service_bytes", "8:0 Read 3\n8:1 Read 5\n8:1 Write 7\nTotal 15")
			rows := s.dockerGroups().Rows
			if len(rows) != 1 {
				t.Fatal(rows)
			}
			row := rows[0]
			if row["id"] != id || row["cpu.max"] != "max 100000" || row["memory.max"] != "max" || row["usage_usec"] != uint64(45) || row["throttled_usec"] != uint64(123) || row["oom_kill"] != uint64(4) || row["rbytes"] != uint64(8) {
				t.Fatal(row)
			}
			put("unified", "io.stat", "8:0 rbytes=6 wbytes=9\n8:1 rbytes=7 wbytes=2")
			put("unified", "pids.current", "8")
			put("unified", "cpu.stat", "usage_usec 78")
			rows = s.dockerGroups().Rows
			if len(rows) != 1 || rows[0]["pids.current"] != "8" || rows[0]["memory.current"] != "4096" || rows[0]["usage_usec"] != uint64(78) || rows[0]["rbytes"] != uint64(13) {
				t.Fatal(rows)
			}
		})
	}
}

func TestCapabilities(t *testing.T) {
	s, _ := newTestService(t)
	writeFile(t, filepath.Join(s.BaseProc, "self/status"), "Seccomp:\t2\nNoNewPrivs: 1\n")
	writeFile(t, filepath.Join(s.BaseProc, "self/attr/current"), "diagnosis_agent (enforce)")
	writeFile(t, filepath.Join(s.BaseProc, "self/mountinfo"), "0 - cgroup cpu\n1 - cgroup2 unified")
	v, err := s.Call(context.Background(), "get_capabilities", nil)
	if err != nil {
		t.Fatal(err)
	}
	m := v.(result)
	if m["cgroup"] != "hybrid" || m["Seccomp"] != "2" || m["apparmor"] != "diagnosis_agent (enforce)" {
		t.Fatal(m)
	}
}

func TestBoundedContainerScan(t *testing.T) {
	s, _ := newTestService(t)
	for i := range 257 {
		writeFile(t, filepath.Join(s.BaseSys, "fs/cgroup/docker", fmt.Sprintf("%064x", i), "memory.current"), "3")
	}
	scan := s.dockerGroups()
	if !scan.Truncated || len(scan.Rows) != 256 {
		t.Fatal("expected scan cap")
	}
}
