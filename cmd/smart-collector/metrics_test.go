package main

import (
	"github.com/ASlava12/diagnosis/internal/snapshot"
	"testing"
)

func TestMetricInputs(t *testing.T) {
	fixtures := map[string]string{
		snapshot.IOStat:   `{"sysstat":{"hosts":[{"statistics":[{"disk":[{"disk_device":"sda","util":90}]},{"disk":[{"disk_device":"sda","util":0,"rkB/s":8},{"disk_device":"untrusted","util":1}]}]}]}}`,
		snapshot.MPStat:   `{"sysstat":{"hosts":[{"statistics":[{"cpu-load":[{"cpu":"all","idle":95},{"cpu":"0","idle":0,"usr":100}]}]}]}}`,
		snapshot.VMStat:   "procs\nr b si so in cs\n0 0 0 0 0 0\n1 2 3 4 5 6",
		snapshot.NUMAStat: "node0 node1\nnuma_hit 1 2\nnuma_miss 3 4\nlocal_node 5 6\nother_node 7 8",
		snapshot.LSCPU:    "# cpu,core,socket,node\n0,4,0,1\n",
		snapshot.LSBlk:    `{"blockdevices":[{"kname":"nvme0n1","phy-sec":4096,"log-sec":512,"disc-max":16384,"serial":"secret"}]}`,
	}
	m := collectMetrics(func(path string, args ...string) ([]byte, int) { return []byte(fixtures[path]), 0 })
	if len(m.DiskIO) != 1 || *m.DiskIO[0].Util != 0 || *m.DiskIO[0].ReadKiB != 8 || len(m.CPUs) != 1 || m.CPUs[0].Idle != 0 || m.VM == nil || m.VM.Switches != 6 || len(m.NUMA) != 2 || m.NUMA[1].Other != 8 || len(m.Topology) != 1 || m.Topology[0].Core != 4 || len(m.Geometry) != 1 || m.Geometry[0].Physical != 4096 {
		t.Fatalf("bad metrics %+v", m)
	}
	for _, code := range []int{-1, 0, 1} {
		bad := collectMetrics(func(string, ...string) ([]byte, int) { return []byte("unexpected"), code })
		if bad.VM != nil || len(bad.CPUs)+len(bad.Topology)+len(bad.Geometry)+len(bad.NUMA)+len(bad.DiskIO) != 0 {
			t.Fatal("unexpected data")
		}
	}
}
