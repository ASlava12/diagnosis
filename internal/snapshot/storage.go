package snapshot

import "slices"

const LVM = "/usr/sbin/lvm"
const Zpool = "/usr/sbin/zpool"

type Volume struct {
	Kind  string  `json:"kind"`
	Name  string  `json:"name"`
	Group string  `json:"group,omitempty"`
	Size  uint64  `json:"size_bytes"`
	Free  *uint64 `json:"free_bytes,omitempty"`
}

func (v Volume) Valid() bool {
	if !Label.MatchString(v.Name) || v.Size == 0 || v.Free != nil && *v.Free > v.Size {
		return false
	}
	switch v.Kind {
	case "vg":
		return v.Group == "" && v.Free != nil
	case "lv":
		return Label.MatchString(v.Group) && v.Free == nil
	case "pv":
		return (v.Group == "" || Label.MatchString(v.Group)) && v.Free != nil
	}
	return false
}

type Vdev struct {
	Pool     string `json:"pool"`
	Index    int    `json:"index"`
	Device   string `json:"device,omitempty"`
	State    string `json:"state"`
	Read     uint64 `json:"read_errors"`
	Write    uint64 `json:"write_errors"`
	Checksum uint64 `json:"checksum_errors"`
}

func (v Vdev) Valid() bool {
	return Label.MatchString(v.Pool) && v.Index >= 0 && v.Index < 128 && (v.Device == "" || BlockName(v.Device)) && slices.Contains([]string{"ONLINE", "DEGRADED", "FAULTED", "OFFLINE", "UNAVAIL", "REMOVED", "SUSPENDED"}, v.State)
}
