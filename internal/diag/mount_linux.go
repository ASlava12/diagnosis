package diag

import "golang.org/x/sys/unix"

func isControllerMount(path, kind string) bool {
	var st unix.Statfs_t
	if unix.Statfs(path, &st) != nil {
		return false
	}
	return kind == "cgroup2" && st.Type == unix.CGROUP2_SUPER_MAGIC || kind == "cgroup" && st.Type == unix.CGROUP_SUPER_MAGIC
}
