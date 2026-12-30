// Package imageworker renders images in a short-lived child process.
//
// Pixel work (decoding, resizing, AVIF/WebP encoding) is the only image work
// the server does, and only for renditions no browser produced: API and plugin
// uploads. Running it in a child started per job means the server process
// never loads codec runtimes, and every byte the work used returns to the OS
// when the child exits. A codec crash or out-of-memory kill ends the child,
// never the core.
package imageworker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/imageprocessing"
	"github.com/walnut-cms/walnutcms/internal/memlimit"
	"github.com/walnut-cms/walnutcms/internal/procenv"
)

const (
	childEnv = "WALNUT_IMAGE_WORKER"
	jobEnv   = "WALNUT_IMAGE_WORKER_JOB"

	// exitInvalidInput marks a job that can never succeed: the image or the
	// transform is invalid. Any other failure may succeed on retry.
	exitInvalidInput = 2

	// The child is a background renderer: one OS thread and a soft heap cap so
	// it yields to request handling. At 40 MP, JPEG and PNG peak below
	// 500 MiB, while WebP and AVIF can need 1 to 2 GiB.
	childMaxProcs    = "1"
	childMemoryLimit = 1 << 30

	// DefaultTimeout bounds one render. Slow is acceptable; stuck is not.
	DefaultTimeout = 5 * time.Minute

	// maxOutputBytes caps what the parent buffers from the child. The largest
	// permitted output (40 MP) stays well below this even as PNG.
	maxOutputBytes = 256 << 20
	maxErrorBytes  = 4 << 10
)

// ErrInvalidImage wraps failures caused by the image or transform itself.
// Retrying such a job cannot succeed.
var ErrInvalidImage = errors.New("image cannot be rendered")

// ErrKilled means the operating system ended the child, in practice because
// the image needs more memory than this server allows. It rarely succeeds on
// retry.
var ErrKilled = errors.New("the image needs more memory than this server allows")

type job struct {
	MimeType      string                    `json:"mime_type"`
	Transform     imageprocessing.Transform `json:"transform"`
	MaxInputBytes int64                     `json:"max_input_bytes"`
}

// RunIfChild turns the current process into an image worker when it was
// started by Render, and exits when the job is done. Call it first in main and
// in TestMain of packages whose tests render images, before any setup.
func RunIfChild() {
	if os.Getenv(childEnv) != "1" {
		return
	}
	os.Exit(runChild(os.Getenv(jobEnv), os.Stdin, os.Stdout, os.Stderr))
}

func runChild(encodedJob string, stdin io.Reader, stdout, stderr io.Writer) int {
	lowerPriority()
	var spec job
	if err := json.Unmarshal([]byte(encodedJob), &spec); err != nil || spec.MimeType == "" || spec.MaxInputBytes <= 0 {
		fmt.Fprint(stderr, "invalid image worker job")
		return 1
	}
	data, err := io.ReadAll(io.LimitReader(stdin, spec.MaxInputBytes+1))
	if err != nil {
		fmt.Fprintf(stderr, "read source image: %v", err)
		return 1
	}
	if int64(len(data)) > spec.MaxInputBytes {
		fmt.Fprint(stderr, "source image exceeds its accepted upload size")
		return exitInvalidInput
	}
	result, err := imageprocessing.TransformImage(data, spec.MimeType, spec.Transform)
	if err != nil {
		// TransformImage is a pure function of its input, so its errors are
		// permanent. Resource exhaustion kills the process instead.
		fmt.Fprint(stderr, err.Error())
		return exitInvalidInput
	}
	if _, err := stdout.Write(result.Bytes); err != nil {
		fmt.Fprintf(stderr, "write rendition: %v", err)
		return 1
	}
	return 0
}

// Render transforms the image read from source in a child process and returns
// the encoded rendition in the source format. maxInputBytes is the accepted
// size of the stored original.
func Render(ctx context.Context, source io.Reader, mimeType string, spec imageprocessing.Transform, maxInputBytes int64) (*imageprocessing.Result, error) {
	if maxInputBytes <= 0 {
		return nil, errors.New("image worker needs a positive input byte limit")
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locate image worker executable: %w", err)
	}
	encodedJob, err := json.Marshal(job{MimeType: mimeType, Transform: spec, MaxInputBytes: maxInputBytes})
	if err != nil {
		return nil, err
	}

	cmd := exec.CommandContext(ctx, executable)
	cmd.Env = procenv.Isolated(map[string]string{
		childEnv:     "1",
		jobEnv:       string(encodedJob),
		"GOMAXPROCS": childMaxProcs,
		"GOMEMLIMIT": strconv.FormatInt(childMemory(), 10),
	})
	cmd.Stdin = source
	output := &cappedBuffer{limit: maxOutputBytes}
	diagnostics := &cappedBuffer{limit: maxErrorBytes, truncate: true}
	cmd.Stdout = output
	cmd.Stderr = diagnostics
	// Do not wait indefinitely for pipe copies after the child is killed.
	cmd.WaitDelay = 5 * time.Second

	runErr := cmd.Run()
	message := strings.TrimSpace(diagnostics.String())
	if runErr != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("image worker stopped: %w", ctxErr)
		}
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) && exitErr.ExitCode() == exitInvalidInput {
			return nil, fmt.Errorf("%w: %s", ErrInvalidImage, message)
		}
		if exitErr != nil && killed(exitErr.ProcessState) {
			return nil, ErrKilled
		}
		if message != "" {
			return nil, fmt.Errorf("image worker failed: %v: %s", runErr, message)
		}
		return nil, fmt.Errorf("image worker failed: %w", runErr)
	}

	data := output.Bytes()
	metadata, err := imageprocessing.Analyze(data, mimeType)
	if err != nil {
		return nil, fmt.Errorf("image worker produced an unreadable rendition: %w", err)
	}
	return &imageprocessing.Result{Bytes: data, MimeType: mimeType, Width: metadata.Width, Height: metadata.Height}, nil
}

// childMemory leaves a quarter of a limited worker's memory to the worker
// itself and to what the collector does not count.
func childMemory() int64 {
	if limit, ok := memlimit.Limit(); ok {
		return min(childMemoryLimit, limit/4*3)
	}
	return childMemoryLimit
}

// cappedBuffer stops the child's output copy once limit is reached, so a
// misbehaving child cannot grow the parent's memory. With truncate it keeps
// the first limit bytes and discards the rest instead of failing.
type cappedBuffer struct {
	bytes.Buffer
	limit    int
	truncate bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - b.Len()
	if len(p) <= remaining {
		return b.Buffer.Write(p)
	}
	if !b.truncate {
		return 0, errors.New("image worker output exceeds its limit")
	}
	if remaining > 0 {
		_, _ = b.Buffer.Write(p[:remaining])
	}
	return len(p), nil
}
