package diag

import (
	"path/filepath"
	"testing"
	"time"
)

func TestNetworkIntervals(t *testing.T) {
	s, root := newTestService(t)
	for path, data := range map[string]string{
		"proc/net/snmp":                            "Tcp: OutSegs RetransSegs\nTcp: 50 4",
		"proc/net/dev":                             "eth0: 1250000 0 0 0 0 0 0 0 5000 0",
		"proc/net/sockstat":                        "TCP: inuse 3 mem 11",
		"proc/sys/net/ipv4/tcp_mem":                "5 10 20",
		"sys/class/net/eth0/speed":                 "10",
		"sys/class/net/eth0/operstate":             "up",
		"sys/class/net/bond0/bonding/mode":         "active-backup 1",
		"sys/class/net/bond0/bonding/slaves":       "eth0",
		"sys/class/net/bond0/bonding/active_slave": "eth0",
		"sys/class/net/br0/bridge/stp_state":       "1",
		"sys/class/net/br0/brif/bond0/state":       "3",
	} {
		writeFile(t, filepath.Join(root, path), data)
	}
	if s.saturation() != nil || s.retransmissions() != nil {
		t.Fatal("rates without samples")
	}
	b := s.networkPoint(s.proc("net/dev"))
	a := &networkPoint{at: b.at.Add(-10 * time.Second), links: map[string]byteCounts{"eth0": {}}, out: 35, retrans: 1, valid: true}
	s.history = &ring{previous: a, latest: b}
	if s.retransmissions()["retransmitted_segments"] != uint64(3) || s.saturation()["interfaces"].([]result)[0]["rx_percent"] != float64(10) {
		t.Fatal("bad rates")
	}
	if s.socketPressure()["above_pressure_threshold"] != true {
		t.Fatal(s.socketPressure())
	}
	if s.linkGroups(true)["interfaces"].([]result)[0]["active_slave"] != "eth0" || s.linkGroups(false)["interfaces"].([]result)[0]["members"].([]result)[0]["bridge_state"] != uint64(3) {
		t.Fatal("bad link topology")
	}
	b.retrans = 0
	b.links["eth0"] = byteCounts{0, 1}
	a.links["eth0"] = byteCounts{10, 1}
	if s.saturation() != nil || s.retransmissions() != nil {
		t.Fatal("counter reset presented as interval")
	}
}
