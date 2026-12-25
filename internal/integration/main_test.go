package integration

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/imageworker"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

var sharedEnv *testsupport.TestEnv

func TestMain(m *testing.M) {
	// Render jobs re-execute the test binary as the isolated image worker.
	imageworker.RunIfChild()
	env, err := testsupport.SetupMain()
	if err != nil {
		if errors.Is(err, testsupport.ErrDockerUnavailable) {
			fmt.Fprintf(os.Stderr, "skipping integration tests: %v\n", err)
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "setup integration tests: %v\n", err)
		os.Exit(1)
	}

	sharedEnv = env
	code := m.Run()
	if err := env.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "close integration test environment: %v\n", err)
		code = 1
	}
	os.Exit(code)
}

func setupSeed(t *testing.T) (*testsupport.TestEnv, testsupport.Fixtures) {
	t.Helper()
	env := testsupport.Setup(t)
	env.Reset(t)
	return env, env.Seed(t)
}
