# Optional hardware collector

The hardware snapshot is stored at `/run/diagnosis/smart.json`. A separate systemd timer starts `diagnosis-smart.service` after 15 seconds and every 15 minutes thereafter. MCP calls cannot change the schedule, choose devices to probe or launch a command. No hardware utility is included in the MCP container.

## Utility integrity

The DEB and standalone installers record SHA-256 digests of the supported utilities already present in `/etc/diagnosis-utilities.sha256`. Treat this first installation as a trust decision. Verify the host and utility packages first. The collector checks the root-owned file, directory permissions and hash before running a fixed command through its open file descriptor. This covers the executable itself. Interpreters, shared libraries and root access remain part of the trusted host.

After installing or upgrading a utility, its tools stay hidden until an administrator approves the new inventory and a fresh sample is available. Review all changes first. On a packaged installation run

```sh
sudo /usr/lib/diagnosis/diagnosis-smart --print-utility-hashes | diff -u /etc/diagnosis-utilities.sha256 -
sudo /usr/lib/diagnosis/admin --pin-utilities
```

For standalone installations use `/usr/local/bin/diagnosis-smart` and `sudo sh diagnosis-admin.sh --pin-utilities` from the verified release. The admin command refreshes **all** supported hashes. Agent upgrades preserve existing pins. If installing binaries manually, capture the reviewed output of `--print-utility-hashes` and install it as `/etc/diagnosis-utilities.sha256` owned by root with mode 0644. Remove it with the manual installation.

## Tools

- `get_disk_smart` with `{}` lists configured disks. With `{"device":"/dev/nvme0n1"}` it returns a single cached record. The name must match a record exactly.
- `get_hardware_sensors` returns the cached numeric channels from `sensors -j`. The available kinds are `temperature_c`, `fan_rpm` and `voltage_v`. Chip indices are local to the sample. Hardware labels and raw command output are discarded.
- `get_temperatures` still reads sysfs live. `get_disk_usage` still uses statfs directly. No df or hddtemp subprocess is needed.

### Optional performance diagnostics

All six calls below take an empty object. The collector runs these utilities from `/usr/bin` with fixed arguments after dropping capabilities.

| Tool | Source | Data |
| --- | --- | --- |
| `get_disk_io` | `iostat` | Read and write KiB/s, wait times in ms, queue depth and utilization |
| `get_cpu_usage` | `mpstat` | Logical CPU user, system, I/O wait and idle percentages |
| `get_vm_activity` | `vmstat` | Runnable and blocked tasks, swap traffic, interrupts and context switches |
| `get_numa_stats` | `numastat` | Per-node hits, misses, local and remote allocations |
| `get_cpu_topology` | `lscpu` | Logical CPU, core, socket and NUMA node IDs |
| `get_disk_geometry` | `lsblk` | Logical and physical sectors, I/O sizes and discard limits in bytes |

The first three tools report a **one-second sample** per collection cycle. Check `sample_seconds`, `age_seconds` and `collected_at` before using the numbers. A sample cannot establish sustained utilization over the 15-minute refresh interval. Results are limited to 512 logical CPUs, 128 block devices and 128 NUMA nodes.

### Discovery and removal

Optional tools require a valid snapshot at most 30 minutes old, usable data for the requested source and an executable file at its fixed path. Missing binaries, failed commands and unsupported output formats do not create tools. A removed binary hides its tools even if cached readings remain. A newly installed utility becomes visible after explicit hash approval and a successful collection. The last good sample can survive a failed publication until expiry.

The server checks availability on discovery and dispatch, including Code Mode. Every 30 seconds it also checks for changes and sends MCP tool list notifications. Clients that ignore these notifications should refresh their tool list. SMART availability is checked separately for each recorded source. A sleeping drive can report `standby` with `available=false`. Missing readings never imply a passing health check.

## Installation on Linux

Build static binaries with `make linux`. Use the correct architecture for the host. The collector looks for `/usr/sbin/smartctl`, optional NVMe fallback `/usr/sbin/nvme` and `/usr/bin/sensors`. It never installs packages. Without a device drop-in the service skips SMART and still collects sensors and performance data.

Review [devices.conf.example](../deploy/systemd/devices.conf.example) for the local hardware. List each approved whole device once in the command and give it an individual read-only DeviceAllow entry. The example grants CAP_SYS_ADMIN for NVMe admin commands on kernels that require it. This is a broad capability. Omit it where unnecessary. ATA pass-through may need CAP_SYS_RAWIO instead. Device names may change after hardware replacement. Review the allowlist when changing drives.

Run the following on the host with the build artifacts and unit files present. The example assumes an approved NVMe namespace and an amd64 host.

```bash
sudo install -m 755 dist/diagnosis-smart-linux-amd64 /usr/local/bin/diagnosis-smart
sudo install -m 644 deploy/systemd/diagnosis-smart.{service,timer} /etc/systemd/system/
sudo install -d /etc/systemd/system/diagnosis-smart.service.d
sudo install -m 644 deploy/systemd/devices.conf.example /etc/systemd/system/diagnosis-smart.service.d/devices.conf
sudo systemctl daemon-reload
sudo systemctl enable --now diagnosis-smart.timer
systemctl list-timers diagnosis-smart.timer
sudo journalctl -u diagnosis-smart.service -n 10
```

Check the snapshot after the first timer event. The oneshot service normally returns to inactive between samples. To stop collection, disable the timer with `sudo systemctl disable --now diagnosis-smart.timer`. The last snapshot remains until removed or rebooted.

## Boundaries

The collector runs as root under systemd with network isolation, a read-only system, restricted devices and a dedicated runtime directory. Each fixed command has an eight-second timeout and a 1 MiB stdout limit. The collector requests a standby skip for non-NVMe disks where supported. It never schedules a self-test. A drive or bridge without power-state reporting may still wake up.

Before running lm-sensors, performance utilities and publishing the file, the collector drops all Linux capabilities across Go threads. The collector must be built with CGO disabled. The sanitized snapshot is atomically replaced, owned by root, mode 0644 and readable by local users. It contains only selected counters, device names, health states, source identifiers and numeric sensor data. The file is limited to 256 KiB. The default distroless image exposes only built-in tools. Mounting a snapshot alone cannot enable extra tools because the corresponding binaries must also be present. Never mount raw devices into the MCP container.
