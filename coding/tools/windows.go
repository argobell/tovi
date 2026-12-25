//go:build windows

package tools

import (
	"context"
	"os/exec"
	"strconv"
)

func runProcess(_ context.Context, cmd *exec.Cmd) error {
	cmd.Cancel = func() error {
		if err := exec.Command("taskkill.exe", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F").Run(); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	return cmd.Run()
}
