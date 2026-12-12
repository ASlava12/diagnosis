// Package diag implements read-only Linux diagnostic sources.
package diag

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Runner executes allow-listed diagnostic binaries without a shell.
type Runner struct {
	Timeout     time.Duration
	MaxOutput   int64
	ResolvePath func(string) (string, error)
	Now         func() time.Time
}

// NewDefaultRunner returns a production command runner.
func NewDefaultRunner(timeout time.Duration, maxOutput int64) *Runner {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	if maxOutput <= 0 {
		maxOutput = 1 << 20
	}
	return &Runner{
		Timeout:     timeout,
		MaxOutput:   maxOutput,
		ResolvePath: exec.LookPath,
		Now:         time.Now,
	}
}

type commandResult struct {
	stdout []byte
	stderr []byte
	code   int
}

// Allowed command shapes. Each method constructs argv explicitly; the LLM
// only ever supplies a validated device path, never raw arguments.
var devicePattern = regexp.MustCompile(`^/dev/(nvme\d+n?\d*|sd[a-z]+|hd[a-z]|vd[a-z]+|xvd[a-z]+|ada\d+|mmcblk\d+)$`)

func validateDevice(dev string) error {
	dev = filepath.Clean(strings.TrimSpace(dev))
	if !strings.HasPrefix(dev, "/dev/") {
		return errors.New("device must start with /dev/")
	}
	if !devicePattern.MatchString(dev) {
		return fmt.Errorf("unexpected device name %q", dev)
	}
	return nil
}

func (r *Runner) run(ctx context.Context, name string, args ...string) (commandResult, error) {
	if r == nil {
		return commandResult{}, errors.New("command runner is not configured")
	}
	if r.ResolvePath == nil {
		r.ResolvePath = exec.LookPath
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	maxOutput := r.MaxOutput
	if maxOutput <= 0 {
		maxOutput = 1 << 20
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	path, err := r.ResolvePath(name)
	if err != nil {
		return commandResult{}, fmt.Errorf("%s is not installed: %w", name, err)
	}
	cmd := exec.CommandContext(cctx, path, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/sbin:/usr/sbin:/bin:/usr/bin", "LC_ALL=C"}
	var stdout, stderr = &limitedBuffer{limit: maxOutput}, &limitedBuffer{limit: maxOutput}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = 2 * time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		pgid, err := syscall.Getpgid(cmd.Process.Pid)
		if err != nil {
			return cmd.Process.Kill()
		}
		return syscall.Kill(-pgid, syscall.SIGKILL)
	}
	runErr := cmd.Run()
	code := 0
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	if cctx.Err() != nil {
		return commandResult{}, fmt.Errorf("command %s timed out", name)
	}
	if stdout.exceeded() || stderr.exceeded() {
		return commandResult{}, fmt.Errorf("command %s produced too much output (limit %d bytes)", name, maxOutput)
	}
	if runErr != nil {
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			return commandResult{stdout: stdout.Bytes(), stderr: stderr.Bytes(), code: code}, nil
		}
		return commandResult{stdout: stdout.Bytes(), stderr: stderr.Bytes(), code: code}, runErr
	}
	return commandResult{stdout: stdout.Bytes(), stderr: stderr.Bytes(), code: code}, nil
}

// SmartCTLAll runs `smartctl --all --json=s DEVICE`.
func (r *Runner) SmartCTLAll(ctx context.Context, device string) ([]byte, error) {
	if err := validateDevice(device); err != nil {
		return nil, err
	}
	res, err := r.run(ctx, "smartctl", "--all", "--json=s", device)
	if err != nil {
		return nil, err
	}
	if len(res.stdout) == 0 {
		return nil, fmt.Errorf("smartctl produced no output (exit %d): %s", res.code, truncate(res.stderr, 512))
	}
	return res.stdout, nil
}

// NVMeSmartLogJSON runs `nvme smart-log --output-format=json DEVICE`.
func (r *Runner) NVMeSmartLogJSON(ctx context.Context, device string) ([]byte, error) {
	if err := validateDevice(device); err != nil {
		return nil, err
	}
	res, err := r.run(ctx, "nvme", "smart-log", "--output-format=json", device)
	if err != nil {
		return nil, err
	}
	if len(res.stdout) == 0 {
		return nil, fmt.Errorf("nvme produced no output (exit %d): %s", res.code, truncate(res.stderr, 512))
	}
	return res.stdout, nil
}

// HDDTemp runs `hddtemp --unit=C DEVICE`.
func (r *Runner) HDDTemp(ctx context.Context, device string) (string, error) {
	if err := validateDevice(device); err != nil {
		return "", err
	}
	res, err := r.run(ctx, "hddtemp", "--unit=C", device)
	if err != nil {
		return "", err
	}
	return string(truncate(res.stdout, 2048)), nil
}

// Sensors runs `sensors -u` for parseable temperatures.
func (r *Runner) Sensors(ctx context.Context) (string, error) {
	res, err := r.run(ctx, "sensors", "-u")
	if err != nil {
		return "", err
	}
	if res.code != 0 && len(res.stdout) == 0 {
		return "", fmt.Errorf("sensors exit %d: %s", res.code, truncate(res.stderr, 512))
	}
	return string(truncate(res.stdout, 1<<20)), nil
}

func truncate(b []byte, n int64) []byte {
	if int64(len(b)) <= n {
		return b
	}
	return append(append([]byte(nil), b[:n]...), []byte("...(truncated)")...)
}

// limitedBuffer is an io.Writer that never grows past a byte limit. It reports
// overflow via exceeded() and discards the rest of the stream, so a chatty
// command cannot exhaust server memory before the limit is enforced.
type limitedBuffer struct {
	buf   bytes.Buffer
	limit int64
	over  bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.over {
		return len(p), nil
	}
	if int64(b.buf.Len()+len(p)) > b.limit {
		remaining := b.limit - int64(b.buf.Len())
		if remaining > 0 {
			b.buf.Write(p[:remaining])
		}
		b.over = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *limitedBuffer) exceeded() bool { return b.over }

func (b *limitedBuffer) Bytes() []byte { return b.buf.Bytes() }
