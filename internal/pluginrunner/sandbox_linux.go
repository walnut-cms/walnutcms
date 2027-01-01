//go:build linux

package pluginrunner

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/landlock-lsm/go-landlock/landlock"
	llsys "github.com/landlock-lsm/go-landlock/landlock/syscall"
	"golang.org/x/sys/unix"

	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

type sandbox struct {
	cfg       Config
	execPath  string
	isolation runnerproto.Isolation
	cgroups   *cgroupParent
}

func newSandbox(cfg Config) (*sandbox, error) {
	execPath, err := resolveExecPath(cfg.ExecPath)
	if err != nil {
		return nil, fmt.Errorf("locate plugin-exec shim: %w", err)
	}
	abi, abiErr := llsys.LandlockGetABIVersion()
	if abiErr != nil {
		abi = 0
	}
	// A non-dumpable runner hides /proc/<pid>/environ and memory from
	// plugins running as the same user, which is what keeps the runner
	// secret (or, embedded, the CMS secrets) out of their reach.
	nonDumpable := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0) == nil

	sb := &sandbox{cfg: cfg, execPath: execPath}
	if cfg.CgroupDir != "" {
		parent, err := setupCgroupParent(cfg.CgroupDir)
		if err != nil {
			slog.Warn("Per-run plugin limits are unavailable; runs share the runner's limits", "cgroup_dir", cfg.CgroupDir, "error", err)
		} else {
			sb.cgroups = parent
		}
	}

	fence := runnerproto.NetworkFenceNone
	switch {
	case cfg.NetworkFence == NetworkFenceIsolated:
		fence = runnerproto.NetworkFenceDeployment
	case cfg.NetworkFence == NetworkFenceLoopback && abi >= 4:
		// The deployment limits addresses to this host and Landlock limits
		// ports to the CMS and the egress proxy: together, no other route.
		fence = runnerproto.NetworkFenceDeployment
	case abi >= 4:
		fence = runnerproto.NetworkFenceLandlock
	}
	if cfg.NetworkFence == NetworkFenceLoopback && abi < 4 {
		slog.Warn("Landlock network rules need kernel ABI 4; plugins can reach every port on this host", "landlock_abi", abi)
	}
	// A plugin running as root can use services that trust root, such as the
	// Docker socket, and through them read any secret on the host.
	secretsFenced := nonDumpable && os.Geteuid() != 0
	if cfg.Mode == runnerproto.ModeEmbedded {
		// Embedded plugins share the CMS filesystem (.env, data) and need
		// Landlock to be kept away from it.
		secretsFenced = secretsFenced && abi >= 1
	}
	sb.isolation = runnerproto.Isolation{
		FilesystemFence: abi >= 1,
		LandlockABI:     abi,
		NetworkFence:    fence,
		ProcessFence:    abi >= 6,
		PerRunLimits:    sb.cgroups != nil,
		SecretsFenced:   secretsFenced,
	}
	if abi == 0 {
		slog.Warn("Landlock is unavailable on this kernel; plugins are not limited to their own files", "error", abiErr)
	}
	return sb, nil
}

func (s *sandbox) start(l sandboxLaunch) (*sandboxProcess, error) {
	spec := execSpec{
		Entrypoint:      entrypointPath(l),
		Args:            l.spec.Args,
		WorkDir:         l.workDir,
		ReadOnlyDirs:    append([]string{l.packageDir}, systemReadOnlyDirs...),
		ReadWriteDirs:   []string{l.workDir},
		ReadOnlyFiles:   systemReadOnlyFiles,
		ReadWriteFiles:  []string{"/dev/null", "/dev/zero", "/dev/full", "/dev/tty"},
		ConnectTCPPorts: allowedPorts(s.cfg, l.env),
		AllowDNS:        true,
	}
	payload, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	specReader, specWriter, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer specReader.Close()

	cmd := exec.Command(s.execPath, ExecShimCommand)
	cmd.Env = l.env
	cmd.Dir = l.workDir
	cmd.Stdout = l.output
	cmd.Stderr = l.output
	cmd.WaitDelay = outputDrainDelay
	cmd.ExtraFiles = []*os.File{specReader}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}

	var group *cgroupRun
	if s.cgroups != nil {
		group, err = s.cgroups.newRun(l.spec.RunID, l.spec.MemoryLimitMB)
		if err != nil {
			slog.Warn("Per-run cgroup unavailable; run shares the runner's limits", "run_id", l.spec.RunID, "error", err)
			group = nil
		} else {
			cmd.SysProcAttr.UseCgroupFD = true
			cmd.SysProcAttr.CgroupFD = group.fd
		}
	}

	if err := cmd.Start(); err != nil {
		_ = specWriter.Close()
		if group != nil {
			group.remove()
		}
		return nil, err
	}
	if group != nil {
		group.closeFD()
	}
	_, writeErr := specWriter.Write(payload)
	closeErr := specWriter.Close()
	pid := cmd.Process.Pid
	process := &sandboxProcess{
		cmd: cmd,
		signal: func(kill bool) {
			sig := syscall.SIGTERM
			if kill {
				sig = syscall.SIGKILL
				if group != nil {
					group.killAll()
				}
			}
			_ = syscall.Kill(-pid, sig)
		},
	}
	if group != nil {
		process.cleanup = group.remove
		process.oom = group.oomKilled
	}
	if err := errors.Join(writeErr, closeErr); err != nil {
		process.kill()
		_, _ = process.wait()
		return nil, fmt.Errorf("hand sandbox spec to shim: %w", err)
	}
	return process, nil
}

var systemReadOnlyDirs = []string{
	"/usr", "/lib", "/lib64", "/lib32", "/bin", "/sbin",
	"/etc/ssl", "/etc/ca-certificates", "/etc/pki", "/usr/share/zoneinfo",
	// Runtimes read /proc/self; a non-dumpable runner keeps its own
	// /proc entries unreadable to the plugin.
	"/proc",
}

var systemReadOnlyFiles = []string{
	"/etc/resolv.conf", "/etc/hosts", "/etc/nsswitch.conf", "/etc/passwd", "/etc/group",
	"/etc/localtime", "/etc/mime.types", "/etc/host.conf", "/etc/gai.conf",
	"/dev/urandom", "/dev/random",
}

// RunExecShim is the plugin-exec entry point. It reads the sandbox spec,
// applies resource limits and the Landlock domain to itself, and execs the
// plugin, which inherits every restriction. It never returns on success.
func RunExecShim() int {
	specFile := os.NewFile(3, "sandbox-spec")
	if specFile == nil {
		fmt.Fprintln(os.Stderr, "plugin-exec: missing sandbox spec")
		return 126
	}
	data, err := io.ReadAll(io.LimitReader(bufio.NewReader(specFile), 1<<20))
	_ = specFile.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, "plugin-exec: read sandbox spec:", err)
		return 126
	}
	var spec execSpec
	if err := json.Unmarshal(data, &spec); err != nil || spec.Entrypoint == "" {
		fmt.Fprintln(os.Stderr, "plugin-exec: invalid sandbox spec")
		return 126
	}

	applyLimits()
	// Make the plugin the kernel's first choice when memory runs out, so
	// the runner and the CMS survive a runaway plugin.
	_ = os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0)

	if err := restrictSelf(spec); err != nil {
		fmt.Fprintln(os.Stderr, "plugin-exec: apply sandbox:", err)
		return 126
	}
	if err := os.Chdir(spec.WorkDir); err != nil {
		fmt.Fprintln(os.Stderr, "plugin-exec: enter work directory:", err)
		return 126
	}
	if err := dropCapabilities(); err != nil {
		fmt.Fprintln(os.Stderr, "plugin-exec: drop capabilities:", err)
		return 126
	}
	argv := append([]string{spec.Entrypoint}, spec.Args...)
	err = syscall.Exec(spec.Entrypoint, argv, os.Environ())
	fmt.Fprintln(os.Stderr, "plugin-exec: start plugin:", err)
	return 127
}

func applyLimits() {
	limits := []struct {
		resource int
		value    uint64
	}{
		{unix.RLIMIT_CORE, 0},
		{unix.RLIMIT_NOFILE, 4096},
	}
	for _, limit := range limits {
		_ = unix.Setrlimit(limit.resource, &unix.Rlimit{Cur: limit.value, Max: limit.value})
	}
}

// restrictSelf applies the strongest Landlock domain the kernel supports.
// BestEffort keeps plugins running on older kernels; the runner reports the
// gap to the admin instead.
func restrictSelf(spec execSpec) error {
	rules := []landlock.Rule{
		landlock.RODirs(spec.ReadOnlyDirs...).IgnoreIfMissing(),
		landlock.RWDirs(spec.ReadWriteDirs...),
		landlock.ROFiles(spec.ReadOnlyFiles...).IgnoreIfMissing(),
		landlock.RWFiles(spec.ReadWriteFiles...).IgnoreIfMissing(),
	}
	for _, port := range spec.ConnectTCPPorts {
		rules = append(rules, landlock.ConnectTCP(port))
	}
	if spec.AllowDNS {
		rules = append(rules, landlock.ConnectTCP(53), landlock.ConnectSendUDP(53), landlock.BindUDP(0))
	}
	return landlock.V11.BestEffort().Restrict(rules...)
}

// dropCapabilities takes away what lets a plugin started as root step around
// the sandbox, such as raw disk access and reading the runner's environment.
// It keeps one capability that opens directories of other users, because the
// runner directory may sit inside one. Landlock still limits the files.
//
// Capabilities belong to a thread, so the caller must exec from this goroutine.
func dropCapabilities() error {
	runtime.LockOSThread()
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var held [2]unix.CapUserData
	if err := unix.Capget(&header, &held[0]); err != nil {
		return err
	}
	// Without no_new_privs, exec would give root every capability back.
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	keep := held[0].Permitted & (1 << unix.CAP_DAC_READ_SEARCH)
	if keep == 0 {
		// Root in a container usually has only this broader one.
		keep = held[0].Permitted & (1 << unix.CAP_DAC_OVERRIDE)
	}
	kept := [2]unix.CapUserData{{Effective: keep, Permitted: keep}}
	return unix.Capset(&header, &kept[0])
}

// cgroupParent is a delegated cgroup v2 directory. The runner moves itself
// into a leaf so each run can get a sibling cgroup with its own limits.
type cgroupParent struct {
	dir string
}

func setupCgroupParent(dir string) (*cgroupParent, error) {
	dir = filepath.Clean(dir)
	if _, err := os.Stat(filepath.Join(dir, "cgroup.controllers")); err != nil {
		return nil, fmt.Errorf("not a cgroup v2 directory: %w", err)
	}
	self := filepath.Join(dir, "runner")
	if err := os.MkdirAll(self, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(self, "cgroup.procs"), []byte(strconv.Itoa(os.Getpid())), 0); err != nil {
		return nil, fmt.Errorf("move runner into its cgroup: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cgroup.subtree_control"), []byte("+memory +pids +cpu"), 0); err != nil {
		return nil, fmt.Errorf("enable cgroup controllers: %w", err)
	}
	return &cgroupParent{dir: dir}, nil
}

type cgroupRun struct {
	dir string
	fd  int
}

func (p *cgroupParent) newRun(runID string, memoryMB int) (*cgroupRun, error) {
	dir := filepath.Join(p.dir, "run-"+runID)
	if err := os.Mkdir(dir, 0o755); err != nil && !os.IsExist(err) {
		return nil, err
	}
	settings := map[string]string{
		"memory.max":      strconv.Itoa(memoryMB << 20),
		"memory.swap.max": "0",
		"pids.max":        "256",
		"cpu.weight":      "50",
	}
	for file, value := range settings {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(value), 0); err != nil && file != "memory.swap.max" {
			_ = os.Remove(dir)
			return nil, fmt.Errorf("set %s: %w", file, err)
		}
	}
	fd, err := unix.Open(dir, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	return &cgroupRun{dir: dir, fd: fd}, nil
}

func (c *cgroupRun) closeFD() {
	if c.fd >= 0 {
		_ = unix.Close(c.fd)
		c.fd = -1
	}
}

func (c *cgroupRun) killAll() {
	_ = os.WriteFile(filepath.Join(c.dir, "cgroup.kill"), []byte("1"), 0)
}

func (c *cgroupRun) oomKilled() bool {
	data, err := os.ReadFile(filepath.Join(c.dir, "memory.events"))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "oom_kill" && fields[1] != "0" {
			return true
		}
	}
	return false
}

func (c *cgroupRun) remove() {
	c.closeFD()
	if err := os.Remove(c.dir); err != nil && !os.IsNotExist(err) {
		c.killAll()
		_ = os.Remove(c.dir)
	}
}

func exitCodeOf(cmd *exec.Cmd, err error) int {
	if cmd.ProcessState == nil {
		return -1
	}
	if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return cmd.ProcessState.ExitCode()
}
