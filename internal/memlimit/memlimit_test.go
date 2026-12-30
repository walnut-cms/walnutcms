package memlimit

import (
	"testing"
	"testing/fstest"
)

func TestCgroupLimit(t *testing.T) {
	const v2, v1 = "sys/fs/cgroup/memory.max", "sys/fs/cgroup/memory/memory.limit_in_bytes"
	for name, test := range map[string]struct {
		files fstest.MapFS
		want  int64
		ok    bool
	}{
		"cgroup v2":           {fstest.MapFS{v2: {Data: []byte("536870912\n")}}, 512 << 20, true},
		"cgroup v1":           {fstest.MapFS{v1: {Data: []byte("268435456\n")}}, 256 << 20, true},
		"cgroup v2 unlimited": {fstest.MapFS{v2: {Data: []byte("max\n")}}, 0, false},
		"cgroup v1 unlimited": {fstest.MapFS{v1: {Data: []byte("9223372036854771712\n")}}, 0, false},
		"no limit":            {fstest.MapFS{}, 0, false},
		"systemd unit": {fstest.MapFS{
			"proc/self/cgroup":                                            {Data: []byte("0::/system.slice/walnutcms-api.service\n")},
			"sys/fs/cgroup/system.slice/memory.max":                       {Data: []byte("max\n")},
			"sys/fs/cgroup/system.slice/walnutcms-api.service/memory.max": {Data: []byte("222298112\n")},
		}, 212 << 20, true},
		"lower limit on the slice": {fstest.MapFS{
			"proc/self/cgroup":                                            {Data: []byte("0::/system.slice/walnutcms-api.service\n")},
			"sys/fs/cgroup/system.slice/memory.max":                       {Data: []byte("104857600\n")},
			"sys/fs/cgroup/system.slice/walnutcms-api.service/memory.max": {Data: []byte("222298112\n")},
		}, 100 << 20, true},
		"systemd unit on cgroup v1": {fstest.MapFS{
			"proc/self/cgroup": {Data: []byte("4:cpu,cpuacct:/other\n3:memory:/system.slice/walnutcms-api.service\n0::/system.slice/walnutcms-api.service\n")},
			v1:                 {Data: []byte("9223372036854771712\n")},
			"sys/fs/cgroup/memory/system.slice/walnutcms-api.service/memory.limit_in_bytes": {Data: []byte("222298112\n")},
		}, 212 << 20, true},
		"container that sees the host's paths": {fstest.MapFS{
			"proc/self/cgroup": {Data: []byte("0::/../docker-1234.scope\n")},
			v2:                 {Data: []byte("536870912\n")},
		}, 512 << 20, true},
	} {
		t.Run(name, func(t *testing.T) {
			if got, ok := cgroupLimit(test.files); ok != test.ok || ok && got != test.want {
				t.Fatalf("cgroupLimit() = %d, %v, want %d, %v", got, ok, test.want, test.ok)
			}
		})
	}
}
