package memlimit

import (
	"testing"
	"testing/fstest"
)

func TestContainerLimit(t *testing.T) {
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
		"no container":        {fstest.MapFS{}, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got, ok := containerLimit(test.files); got != test.want || ok != test.ok {
				t.Fatalf("containerLimit() = %d, %v, want %d, %v", got, ok, test.want, test.ok)
			}
		})
	}
}
