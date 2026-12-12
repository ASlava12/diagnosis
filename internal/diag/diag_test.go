package diag

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func newTestService(t *testing.T) (*Service, string) {
	t.Helper()
	root := t.TempDir()
	proc := filepath.Join(root, "proc")
	sys := filepath.Join(root, "sys")
	etc := filepath.Join(root, "etc")
	_ = os.MkdirAll(proc, 0755)
	_ = os.MkdirAll(sys, 0755)
	_ = os.MkdirAll(etc, 0755)
	svc := &Service{
		FS:       NewSafeFS(proc, sys, etc, root),
		BaseProc: proc,
		BaseSys:  sys,
		BaseEtc:  etc,
		Limits: Limits{
			MaxResultItems: 100,
			MaxOutputBytes: 1 << 20,
			MaxSteps:       20,
			MaxIterations:  100,
			MaxProcessScan: 50,
			MaxCPUSample:   20,
			MaxDepth:       10,
		},
	}
	return svc, root
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	_ = os.MkdirAll(filepath.Dir(path), 0755)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestListProcessesFiltersAndSorts(t *testing.T) {
	svc, root := newTestService(t)
	writeFile(t, filepath.Join(root, "proc", "1", "stat"), "1 (init) S 0 1 1 0 -1 4194304 50 0 0 0 5 10 0 0 0 0 0 1 0 900 0 308 0 0 0 0\n")
	writeFile(t, filepath.Join(root, "proc", "1", "status"), "Name:\tinit\nState:\tS (sleeping)\nUid:\t0\t0\t0\t0\nVmRSS:\t1234 kB\nThreads:\t1\n")
	writeFile(t, filepath.Join(root, "proc", "1", "cmdline"), "/sbin/init\x00--test\x00")

	writeFile(t, filepath.Join(root, "proc", "22", "stat"), "22 (nginx) S 1 22 22 0 -1 4194304 100 0 0 0 15 20 0 0 0 0 0 4 0 1100 0 1417 0 0 0 0\n")
	writeFile(t, filepath.Join(root, "proc", "22", "status"), "Name:\tnginx\nState:\tS (sleeping)\nUid:\t33\t33\t33\t33\nVmRSS:\t5678 kB\nThreads:\t4\n")
	writeFile(t, filepath.Join(root, "proc", "22", "cmdline"), "nginx: master process\x00")
	writeFile(t, filepath.Join(root, "etc", "passwd"), "root:x:0:0:root:/root:/bin/bash\nwww-data:x:33:33::/var/www:/usr/sbin/nologin\n")

	res, err := svc.ListProcesses(context.Background(), map[string]any{
		"limit":     10,
		"sample_ms": 0,
		"sort_by":   "mem",
		"order":     "desc",
		"where":     map[string]any{"state": "S", "name": "contains:nginx"},
	})
	if err != nil {
		t.Fatal(err)
	}
	m := mustMap(t, res)
	procs := sliceAny(m["procs"])
	if len(procs) != 1 {
		t.Fatalf("want 1 filtered proc, got %#v", m)
	}
	first := procs[0].(map[string]any)
	if first["name"] != "nginx" || first["user"] != "www-data" {
		t.Fatalf("unexpected proc map: %#v", first)
	}
	if num(t, first["utime"]) != 15 || num(t, first["stime"]) != 20 || num(t, first["threads"]) != 4 {
		t.Fatalf("unexpected parsed stat: %#v", first)
	}
	if num(t, first["rss_kb"]) != 5678 {
		t.Fatalf("unexpected rss_kb: %#v", first["rss_kb"])
	}
}

func TestProcessStatFieldIndexesAreLinuxSpecOrder(t *testing.T) {
	svc, root := newTestService(t)
	writeFile(t, filepath.Join(root, "proc", "7", "stat"), "7 (bash) S 1 7 7 0 -1 4194304 10 0 0 0 11 22 0 0 0 -10 3 0 66 1234 0 0 0 0 0 0\n")
	writeFile(t, filepath.Join(root, "proc", "7", "status"), "Name:\tbash\nState:\tS (sleeping)\nUid:\t1000\t1000\t1000\t1000\nVmRSS:\t128 kB\nThreads:\t3\n")
	writeFile(t, filepath.Join(root, "proc", "7", "cmdline"), "/bin/bash\x00")
	res, err := svc.ListProcesses(context.Background(), map[string]any{"limit": 10, "sample_ms": 0})
	if err != nil {
		t.Fatal(err)
	}
	proc := mustMap(t, res)["procs"].([]any)[0].(map[string]any)
	if proc["pid"] != json.Number("7") || proc["ppid"] != json.Number("1") {
		t.Fatalf("unexpected pid/ppid: %#v", proc)
	}
	if num(t, proc["utime"]) != 11 || num(t, proc["stime"]) != 22 || num(t, proc["nice"]) != -10 || num(t, proc["threads"]) != 3 || num(t, proc["start_time"]) != 66 {
		t.Fatalf("unexpected parsed stat fields: %#v", proc)
	}
}

func TestSysctlMemoryAndUptime(t *testing.T) {
	svc, root := newTestService(t)
	writeFile(t, filepath.Join(root, "proc", "sys", "kernel", "hostname"), "diag-server\n")
	writeFile(t, filepath.Join(root, "proc", "sys", "vm", "swappiness"), "60\n")
	writeFile(t, filepath.Join(root, "proc", "meminfo"), "MemTotal:       1000 kB\nMemFree:         200 kB\nMemAvailable:    400 kB\nBuffers:          10 kB\nCached:          100 kB\nSwapTotal:       0 kB\nSwapFree:        0 kB\n")
	writeFile(t, filepath.Join(root, "proc", "loadavg"), "0.50 0.25 0.10 1/100 12345\n")
	writeFile(t, filepath.Join(root, "proc", "uptime"), "123.45 500.00\n")
	writeFile(t, filepath.Join(root, "proc", "stat"), "cpu  1 2 3 4\nbtime 1700000000\n")

	sys, err := svc.Sysctl(context.Background(), map[string]any{"filter": "^vm\\."})
	if err != nil {
		t.Fatal(err)
	}
	sysMap := mustMap(t, sys)
	flat := sysMap["flat"].(map[string]any)
	if num(t, flat["vm.swappiness"]) != 60 {
		t.Fatalf("unexpected sysctl: %#v", flat)
	}

	mem, err := svc.Memory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	memMap := mustMap(t, mem)
	if num(t, memMap["used_bytes"]) != 614400 {
		t.Fatalf("unexpected used_bytes: %#v", memMap["used_bytes"])
	}

	up, err := svc.Uptime(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	upMap := mustMap(t, up)
	if num(t, upMap["boot_time_unix"]) != 1700000000 {
		t.Fatalf("unexpected boot: %#v", upMap)
	}
}

func TestListDisksAndNetwork(t *testing.T) {
	svc, root := newTestService(t)
	writeFile(t, filepath.Join(root, "proc", "partitions"), "major minor  #blocks  name\n\n   8        0  104857600 sda\n")
	writeFile(t, filepath.Join(root, "proc", "diskstats"), "   8       0 sda 1000 0 2000 300 400 0 800 90 0 100 120\n")
	writeFile(t, filepath.Join(root, "sys", "block", "sda", "size"), "209715200\n")
	writeFile(t, filepath.Join(root, "sys", "block", "sda", "queue", "rotational"), "1\n")

	disks, err := svc.ListDisks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	dm := mustMap(t, disks)
	list := sliceAny(dm["disks"])
	if len(list) != 1 {
		t.Fatalf("want 1 disk, got %#v", dm)
	}
	d := list[0].(map[string]any)
	if d["name"] != "sda" || num(t, d["size_bytes"]) != 107374182400 {
		t.Fatalf("unexpected disk: %#v", d)
	}

	writeFile(t, filepath.Join(root, "sys", "class", "net", "eth0", "operstate"), "up\n")
	writeFile(t, filepath.Join(root, "sys", "class", "net", "eth0", "statistics", "rx_bytes"), "123\n")
	writeFile(t, filepath.Join(root, "sys", "class", "net", "eth0", "statistics", "tx_bytes"), "456\n")
	netRes, err := svc.NetworkSummary(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	net := mustMap(t, netRes)
	if num(t, net["rx_bytes"]) != 123 || num(t, net["tx_bytes"]) != 456 {
		t.Fatalf("unexpected net: %#v", net)
	}
}

func TestTemperaturesFromSysFS(t *testing.T) {
	svc, root := newTestService(t)
	writeFile(t, filepath.Join(root, "sys", "class", "thermal", "thermal_zone0", "temp"), "55000\n")
	writeFile(t, filepath.Join(root, "sys", "class", "thermal", "thermal_zone0", "type"), "x86_pkg_temp\n")
	res, err := svc.Temperatures(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m := mustMap(t, res)
	temps := sliceAny(m["temps"])
	if len(temps) != 1 {
		t.Fatalf("want 1 temp, got %#v", m)
	}
	if v := num(t, temps[0].(map[string]any)["celsius"]); v != 55.0 {
		t.Fatalf("unexpected temp: %#v", v)
	}
}

func TestSystemInfoCPUFilesystemsAndDNS(t *testing.T) {
	svc, root := newTestService(t)
	writeFile(t, filepath.Join(root, "proc", "sys", "kernel", "hostname"), "diag-test\n")
	writeFile(t, filepath.Join(root, "proc", "sys", "kernel", "osrelease"), "6.8.0\n")
	writeFile(t, filepath.Join(root, "proc", "sys", "kernel", "version"), "#1 SMP\n")
	writeFile(t, filepath.Join(root, "proc", "sys", "kernel", "random", "boot_id"), "boot-uuid\n")
	writeFile(t, filepath.Join(root, "proc", "cpuinfo"), `processor	: 0
vendor_id	: GenuineIntel
model name	: Intel(R) Xeon(R) CPU
cpu MHz		: 2500
physical id	: 0
flags		: fpu vme de pse

processor	: 1
vendor_id	: GenuineIntel
model name	: Intel(R) Xeon(R) CPU
cpu MHz		: 2500
physical id	: 0
flags		: fpu vme de pse
`)
	writeFile(t, filepath.Join(root, "proc", "mounts"), "/dev/sda1 / ext4 rw 0 0\nproc /proc proc rw 0 0\n")
	writeFile(t, filepath.Join(root, "proc", "filesystems"), "nodev\tsysfs\next4\n")
	writeFile(t, filepath.Join(root, "etc", "os-release"), "NAME=\"Test Linux\"\nID=test\nVERSION=\"1.0\"\n")
	writeFile(t, filepath.Join(root, "etc", "hostname"), "diag-test\n")
	writeFile(t, filepath.Join(root, "etc", "resolv.conf"), "nameserver 1.1.1.1\nnameserver 8.8.8.8\nsearch example.com\noptions ndots:2\n")

	sys := mustMap(t, mustCall(t, svc.SystemInfo))
	if sys["hostname"] != "diag-test" || sys["kernel"] != "6.8.0" || sys["boot_id"] != "boot-uuid" || sys["os_id"] != "test" {
		t.Fatalf("unexpected system info: %#v", sys)
	}
	cpu := mustMap(t, mustCall(t, svc.CPUInfo))
	if num(t, cpu["logical_processors"]) != 2 {
		t.Fatalf("unexpected cpu count: %#v", cpu)
	}
	if len(sliceAny(cpu["model_names"])) != 1 || sliceAny(cpu["vendor_ids"])[0] != "GenuineIntel" {
		t.Fatalf("unexpected cpu summary: %#v", cpu)
	}
	fs := mustMap(t, mustCall(t, svc.Filesystems))
	if num(t, fs["mount_count"]) != 2 || num(t, fs["fs_count"]) < 2 {
		t.Fatalf("unexpected filesystems: %#v", fs)
	}
	dns := mustMap(t, mustCall(t, svc.DNS))
	if dns["hostname"] != "diag-test" || len(sliceAny(dns["nameservers"])) != 2 || sliceAny(dns["search"])[0] != "example.com" {
		t.Fatalf("unexpected dns: %#v", dns)
	}
}

func mustCall(t *testing.T, fn func(context.Context) (any, error)) any {
	t.Helper()
	out, err := fn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mustMap(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %#v: %v", v, err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("decode %#v: %v", v, err)
	}
	return m
}

func num(t *testing.T, v any) float64 {
	t.Helper()
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			t.Fatalf("bad number %v: %v", v, err)
		}
		return f
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case string:
		f, err := strconv.ParseFloat(x, 64)
		if err != nil {
			t.Fatalf("bad number %v: %v", v, err)
		}
		return f
	default:
		t.Fatalf("unexpected numeric type %T: %v", v, v)
		return 0
	}
}

func TestParseLmSensorsUsesTempInputsOnlyAndMillidegrees(t *testing.T) {
	out := parseLmSensors(`coretemp-isa-0000
Adapter: ISA adapter
Package id 0:
  temp1_input: 45000.000
  temp1_max: 80000.000
  in0_input: 5100.000
  power1_input: 1410000000.000

nvme-pci-0100
Adapter: PCI adapter
Composite:
  temp1_input: 34300.000
  temp2_input: 41200.000
  energy1_input: 999999.000
`)
	if len(out) != 3 {
		t.Fatalf("want 3 temp sensors, got %#v", out)
	}
	if num(t, out[0]["celsius"]) != 45 || out[0]["name"] != "temp1_input" || out[0]["chip"] != "coretemp-isa-0000" || out[0]["adapter"] != "ISA adapter" {
		t.Fatalf("unexpected first sensor: %#v", out[0])
	}
	if num(t, out[1]["celsius"]) != 34.3 || out[1]["chip"] != "nvme-pci-0100" {
		t.Fatalf("unexpected second sensor: %#v", out[1])
	}
	if num(t, out[2]["celsius"]) != 41.2 {
		t.Fatalf("unexpected third sensor: %#v", out[2])
	}
	for _, item := range out {
		if item["source"] != "sensors -u" {
			t.Fatalf("unexpected source: %#v", item)
		}
	}
}

func TestNVMeSmartTemperatureCelsius(t *testing.T) {
	cases := []struct {
		name string
		raw  float64
		want float64
		ok   bool
	}{
		{"kelvin_342", 342, 68.85, true},
		{"kelvin_307", 307, 33.85, true},
		{"celsius_already_34", 34, 34, true},
		{"negative", -1, 0, false},
		{"too_hot", 1000, 0, false},
	}
	for _, tc := range cases {
		got, ok := nvmeSmartTemperatureCelsius(tc.raw)
		if ok != tc.ok {
			t.Errorf("%s: ok=%v want %v", tc.name, ok, tc.ok)
		}
		if ok && math.Abs(got-tc.want) > 0.01 {
			t.Errorf("%s: got=%v want %v", tc.name, got, tc.want)
		}
	}
}

func TestListProcessesHonorsScanLimit(t *testing.T) {
	svc, root := newTestService(t)
	svc.Limits.MaxProcessScan = 2
	for pid := 1; pid <= 5; pid++ {
		s := strconv.Itoa(pid)
		writeFile(t, filepath.Join(root, "proc", s, "stat"), s+" (p"+s+") S 0 1 1 0 -1 4194304 10 0 0 0 1 1 0 0 0 0 0 0 0 1 0 0\n")
	}
	res, err := svc.ListProcesses(context.Background(), map[string]any{"limit": 10, "sample_ms": 0})
	if err != nil {
		t.Fatal(err)
	}
	m := mustMap(t, res)
	if num(t, m["scanned"]) != 2 || m["scan_truncated"] != true {
		t.Fatalf("unexpected scan guard: %#v", m)
	}
	if num(t, m["count"]) != 2 {
		t.Fatalf("unexpected returned count: %#v", m)
	}
}

func TestListProcessesHonorsCPUSampleLimit(t *testing.T) {
	svc, root := newTestService(t)
	svc.Limits.MaxCPUSample = 1
	for pid := 1; pid <= 2; pid++ {
		s := strconv.Itoa(pid)
		writeFile(t, filepath.Join(root, "proc", s, "stat"), s+" (p"+s+") S 0 1 1 0 -1 4194304 10 0 0 0 "+s+" "+s+" 0 0 0 0 0 0 0 1 0 0\n")
	}
	res, err := svc.ListProcesses(context.Background(), map[string]any{"limit": 10, "sample_ms": 1})
	if err != nil {
		t.Fatal(err)
	}
	m := mustMap(t, res)
	if num(t, m["sample_limit"]) != 1 {
		t.Fatalf("unexpected sample limit: %#v", m)
	}
	if num(t, m["count"]) != 2 {
		t.Fatalf("unexpected count: %#v", m)
	}
}
