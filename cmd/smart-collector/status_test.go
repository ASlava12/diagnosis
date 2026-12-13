package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStatusSanitization(t *testing.T) {
	data := units([]byte("Id=web.service\nEnvironment=SECRET\nActiveState=failed\nNRestarts=3\nTasksCurrent=4\n\nId=db.service\nActiveState=active\nMemoryCurrent=[not set]"))
	if len(data) != 2 || data[0].Restarts != 3 || data[1].Memory != nil {
		t.Fatal(data)
	}
	c, err := dockerState(strings.Repeat("a", 64), strings.NewReader(`{"Name":"/api","RestartCount":2,"Config":{"Env":["SECRET"]},"State":{"Running":true,"Health":{"Status":"healthy","Log":["SECRET"]}}}`))
	b, _ := json.Marshal(c)
	if err != nil || c.State != "running" || c.Health != "healthy" || strings.Contains(string(b), "SECRET") {
		t.Fatal("unexpected Docker output")
	}
}
func TestExtraParsers(t *testing.T) {
	for name, data := range map[string]string{
		"get_gpu_nvidia":    "1, 50, 39, 200, 3072, 55",
		"get_gpu_amd":       `{"card0":{"GPU use (%)":"80"}}`,
		"get_zfs_pools":     "4000 3000 1000 75 ONLINE",
		"get_clock_sync":    "SECRET,2,1,1,1,1,1,1,1,1,1,1,Normal",
		"get_pci_inventory": "00:00.0 0600: 8086:1234",
		"get_dmi_memory":    "Memory Device\nSize: 16 GB",
		"get_ipmi_sensors":  "SECRET | 35 | degrees C | ok",
		"get_cpu_power":     "Busy% PkgTmp\n50.3 60",
		"get_md_details":    "MD_DEVICES=2",
	} {
		rows := parseExtra(name, []byte(data))
		if len(rows) != 1 {
			t.Errorf("%s: %v", name, rows)
		}
	}
}
