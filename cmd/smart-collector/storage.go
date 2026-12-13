package main

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/ASlava12/diagnosis/internal/snapshot"
)

func volumes(data []byte) []snapshot.Volume {
	var doc struct {
		Report []struct {
			VG []struct {
				Name string `json:"vg_name"`
				Size string `json:"vg_size"`
				Free string `json:"vg_free"`
			} `json:"vg"`
			PV []struct {
				Name  string `json:"pv_name"`
				Size  string `json:"pv_size"`
				Free  string `json:"pv_free"`
				Group string `json:"vg_name"`
			} `json:"pv"`
			LV []struct {
				Name  string `json:"lv_name"`
				Size  string `json:"lv_size"`
				Group string `json:"vg_name"`
			} `json:"lv"`
		} `json:"report"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return nil
	}
	var rows []snapshot.Volume
	add := func(kind, name, group, size, free string) {
		n, e := strconv.ParseUint(strings.TrimSpace(size), 10, 64)
		if e != nil {
			return
		}
		v := snapshot.Volume{Kind: kind, Name: name, Group: group, Size: n, Free: number(strings.TrimSpace(free))}
		if v.Valid() && len(rows) < 128 {
			rows = append(rows, v)
		}
	}
	for _, r := range doc.Report {
		for _, v := range r.VG {
			add("vg", v.Name, "", v.Size, v.Free)
		}
		for _, v := range r.PV {
			name, ok := strings.CutPrefix(v.Name, "/dev/")
			if ok {
				add("pv", strings.TrimPrefix(name, "mapper/"), v.Group, v.Size, v.Free)
			}
		}
		for _, v := range r.LV {
			add("lv", v.Name, v.Group, v.Size, "")
		}
	}
	return rows
}

func zfsHealth(data []byte) []snapshot.Vdev {
	var rows []snapshot.Vdev
	pool := ""
	index := 0
	config := false
	for line := range strings.SplitSeq(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if f[0] == "pool:" {
			pool = ""
			if len(f) == 2 && snapshot.Label.MatchString(f[1]) {
				pool = f[1]
			}
			index = 0
			config = false
			continue
		}
		if f[0] == "errors:" {
			config = false
		}
		if f[0] == "NAME" && len(f) >= 5 && f[1] == "STATE" {
			config = true
			continue
		}
		if !config || pool == "" || len(f) < 5 || index == 0 && f[0] != pool {
			continue
		}
		r, w, c := number(f[2]), number(f[3]), number(f[4])
		if r == nil || w == nil || c == nil {
			continue
		}
		row := snapshot.Vdev{Pool: pool, Index: index, State: f[1], Read: *r, Write: *w, Checksum: *c}
		if index != 0 && snapshot.BlockName(f[0]) {
			row.Device = f[0]
		}
		if row.Valid() {
			rows = append(rows, row)
			index++
		}
		if len(rows) >= 128 {
			break
		}
	}
	return rows
}

func storageStatus(s *snapshot.Status, invoke command) {
	if b, code := invoke(snapshot.LVM, "fullreport", "--readonly", "--reportformat", "json", "--units", "b", "--nosuffix",
		"--configreport", "vg", "-o", "vg_name,vg_size,vg_free", "--configreport", "pv", "-o", "pv_name,vg_name,pv_size,pv_free", "--configreport", "lv", "-o", "lv_name,vg_name,lv_size"); code == 0 {
		s.Volumes = volumes(b)
	}
	if b, code := invoke(snapshot.Zpool, "status", "-p"); code == 0 {
		s.Vdevs = zfsHealth(b)
	}
}
