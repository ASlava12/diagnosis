# PoC — read_proc / read_sys unbounded memory

Run from the repo root:

```bash
git checkout -- dist/  # optional, dist is .gitignored
cd report/poc
go test -v -run TestReadFileLimitedIgnoresCapForSparseFile
```

Expected output:

```
returned bytes        = 16 (cap was 16)
declared on-disk size = 512 MiB (sparse; only 1 byte really exists)
process allocated     = 512 MiB during ReadFileLimited
CONFIRMED: 16-byte cap did NOT bound memory; whole 512 MiB file was read
```

The test proves the mechanism (allocation tracks the file size, not the
cap). On a real Linux host with `/proc/kcore` at 128 TiB the same path makes
the Go runtime abort the process before the read completes.
