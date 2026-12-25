package pluginrunner

import (
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

// ExecShimCommand is the argument that turns the CMS binary into the
// sandbox shim. The runner starts "<binary> plugin-exec"; the shim restricts
// itself and then replaces itself with the plugin.
const ExecShimCommand = "plugin-exec"

type sandboxLaunch struct {
	spec       runnerproto.LaunchSpec
	packageDir string
	workDir    string
	env        []string
	output     io.Writer
}

// execSpec is what the runner hands the shim on file descriptor 3. The
// environment travels as the shim's own environment.
type execSpec struct {
	Entrypoint      string   `json:"entrypoint"`
	Args            []string `json:"args"`
	WorkDir         string   `json:"work_dir"`
	ReadOnlyDirs    []string `json:"read_only_dirs"`
	ReadWriteDirs   []string `json:"read_write_dirs"`
	ReadOnlyFiles   []string `json:"read_only_files"`
	ReadWriteFiles  []string `json:"read_write_files"`
	ConnectTCPPorts []uint16 `json:"connect_tcp_ports"`
	AllowDNS        bool     `json:"allow_dns"`
}

// outputDrainDelay bounds how long a finished plugin's output is drained.
// cmd.Wait waits for the stdout and stderr copies, and a child that inherited
// them could hold the pipes open forever; after this delay the pipes are
// closed and the leftover process group is killed.
const outputDrainDelay = 2 * time.Second

type sandboxProcess struct {
	cmd     *exec.Cmd
	signal  func(kill bool)
	cleanup func()
	oom     func() bool

	waitOnce sync.Once
	exitCode int
	waitErr  error
}

func (p *sandboxProcess) terminate() { p.signal(false) }
func (p *sandboxProcess) kill()      { p.signal(true) }

// wait blocks until the plugin exits and returns its exit code. A process
// killed by a signal reports 128 plus the signal number, as shells do.
func (p *sandboxProcess) wait() (int, error) {
	p.waitOnce.Do(func() {
		err := p.cmd.Wait()
		p.exitCode = exitCodeOf(p.cmd, err)
		var exitErr *exec.ExitError
		// ErrWaitDelay only means a leftover child held the output pipes;
		// the plugin itself exited and its code is known.
		if err != nil && !errors.As(err, &exitErr) && !errors.Is(err, exec.ErrWaitDelay) {
			p.waitErr = err
		}
		// Children the plugin left behind die with its group.
		p.signal(true)
		if p.cleanup != nil {
			p.cleanup()
		}
	})
	return p.exitCode, p.waitErr
}

func (p *sandboxProcess) oomKilled() bool {
	return p.oom != nil && p.oom()
}

// allowedPorts returns the TCP ports a plugin may connect to: the CMS API,
// and the egress proxy when the plugin may use the internet.
func allowedPorts(cfg Config, env []string) []uint16 {
	var ports []uint16
	if port := urlPort(cfg.PluginCMSURL); port != 0 {
		ports = append(ports, port)
	}
	for _, entry := range env {
		if len(entry) > len("HTTPS_PROXY=") && entry[:len("HTTPS_PROXY=")] == "HTTPS_PROXY=" {
			if port := urlPort(entry[len("HTTPS_PROXY="):]); port != 0 {
				ports = append(ports, port)
			}
		}
	}
	return ports
}

func urlPort(raw string) uint16 {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return 0
	}
	portText := parsed.Port()
	if portText == "" {
		switch parsed.Scheme {
		case "https":
			return 443
		case "http":
			return 80
		}
		return 0
	}
	if _, _, err := net.SplitHostPort(parsed.Host); err != nil {
		return 0
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return 0
	}
	return uint16(port)
}

func entrypointPath(l sandboxLaunch) string {
	return filepath.Join(l.packageDir, filepath.FromSlash(l.spec.Entrypoint))
}

func resolveExecPath(path string) (string, error) {
	if path != "" {
		return path, nil
	}
	return os.Executable()
}
