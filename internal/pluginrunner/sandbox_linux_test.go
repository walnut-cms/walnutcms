package pluginrunner

import (
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

func init() {
	linuxHelperModes["root-powers"] = probeRootPowers
}

// probeRootPowers exits 0 only when the plugin has none of the powers that
// let root step around the file and process fences.
func probeRootPowers() int {
	if _, err := os.ReadFile("/proc/" + os.Getenv("FENCE_PID") + "/environ"); err == nil {
		fmt.Println("read the runner's environment")
		return 40
	}
	device, err := strconv.Atoi(os.Getenv("FENCE_DEVICE"))
	if err != nil {
		fmt.Println("bad device:", err)
		return 41
	}
	if err := unix.Mknod("disk", unix.S_IFBLK|0o600, device); err == nil {
		fmt.Println("created a device file for the server's disk")
		return 42
	}
	if fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW, 0); err == nil {
		_ = unix.Close(fd)
		fmt.Println("opened a raw network socket")
		return 43
	}
	if err := os.WriteFile("probe.txt", []byte("ok"), 0o600); err != nil {
		fmt.Println("cannot write the work directory:", err)
		return 44
	}
	return 0
}

// The runner directory sits in a home only its owner may enter, as when an
// admin starts the CMS with sudo.
func TestPluginStartedAsRootLosesRootPowers(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	home := t.TempDir()
	const nobody = 65534
	if err := os.Chown(home, nobody, nobody); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	var root unix.Stat_t
	if err := unix.Stat("/", &root); err != nil {
		t.Fatal(err)
	}

	pkg, checksum := helperPackage(t)
	control := &fakeControl{pkg: pkg, reports: map[string]runnerproto.RunReport{}}
	spec := launchSpec("run-root", checksum, "root-powers")
	spec.Env["FENCE_PID"] = strconv.Itoa(os.Getpid())
	spec.Env["FENCE_DEVICE"] = strconv.FormatUint(root.Dev, 10)
	control.queue(spec)
	startRunnerIn(t, control, home+"/plugin-runner")

	report := waitForExit(t, control, "run-root", 30*time.Second)
	if report.ExitCode == nil || *report.ExitCode != 0 {
		t.Fatalf("plugin kept root powers or did not start: error %q log %q", report.Error, report.LogTail)
	}
}
