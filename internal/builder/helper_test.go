package builder

import (
	"context"
	"os"
	"os/exec"
)

func execCommandForTest(ctx context.Context, binPath, sockPath string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, binPath)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"APP_SOCKET=" + sockPath,
		"APP_BASE_PATH=/apps/test-budget",
		"APP_SLUG=test-budget",
	}
	return cmd
}
