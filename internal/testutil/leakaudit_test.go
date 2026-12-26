package testutil_test

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/Toshik1978/tonesmith/internal/testutil"
)

// plantEnv makes TestLeakAuditPlantedLeak plant a leak; it is set only for the test binary that
// TestLeakAuditFailsThePackageRun runs, so a normal run never plants one.
const plantEnv = "TONESMITH_LEAKAUDIT_PLANT"

// plantedSecret is registered and then logged by TestLeakAuditPlantedLeak.
const plantedSecret = "planted-session-token-for-the-leak-audit"

// TestMain fails the run when a secret a test registered turns up in a captured log or a recorded response.
func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithLeakAudit(m))
}

// TestLeakAuditPlantedLeak passes on its own: the leak it plants is found only after every test has run, by the
// package hook, which then fails the run.
func TestLeakAuditPlantedLeak(t *testing.T) {
	if os.Getenv(plantEnv) == "" {
		t.Skip("plants a leak only inside TestLeakAuditFailsThePackageRun")
	}

	testutil.RegisterSecret(t, plantedSecret)
	testutil.NewLogCapture(t).Logger().Info("event", "detail", plantedSecret)
}

func TestLeakAuditFailsThePackageRun(t *testing.T) {
	t.Parallel()

	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLeakAuditPlantedLeak$", "-test.count=1")
	cmd.Env = append(os.Environ(), plantEnv+"=1")

	output, err := cmd.CombinedOutput()

	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("the run with a planted leak ended with %v, want exit code 1; output:\n%s", err, output)
	}

	for _, want := range []string{"leak audit", "TestLeakAuditPlantedLeak", `"detail":"<secret>"`} {
		if !strings.Contains(string(output), want) {
			t.Errorf("output does not contain %q:\n%s", want, output)
		}
	}

	if strings.Contains(string(output), plantedSecret) {
		t.Errorf("output repeats the secret:\n%s", output)
	}
}
