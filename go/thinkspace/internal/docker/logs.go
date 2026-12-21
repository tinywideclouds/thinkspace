package docker

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"strings"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/pkg/stdcopy"
)

// StreamContainerLogs attaches to containerID's multiplexed stdout/stderr logs in a background
// goroutine and forwards lines to logger via stdcopy.StdCopy until ctx is cancelled or the container exits.
func StreamContainerLogs(ctx context.Context, client APIClient, logger *slog.Logger, containerID string, serviceName string) {
	if client == nil || logger == nil || strings.TrimSpace(containerID) == "" {
		return
	}

	logReader, err := client.ContainerLogs(ctx, containerID, container.LogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     true,
		Tail:       "50",
	})
	if err != nil {
		logger.DebugContext(ctx, "skipping container log stream", "service", serviceName, "error", err)
		return
	}

	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()

	scanLines := func(r io.Reader, isErr bool) {
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			if isErr {
				logger.InfoContext(ctx, line, "container", serviceName, "stream", "stderr")
			} else {
				logger.DebugContext(ctx, line, "container", serviceName, "stream", "stdout")
			}
		}
	}

	go scanLines(stdoutR, false)
	go scanLines(stderrR, true)

	go func() {
		defer func() {
			_ = logReader.Close()
			_ = stdoutW.Close()
			_ = stderrW.Close()
		}()
		_, _ = stdcopy.StdCopy(stdoutW, stderrW, logReader)
	}()
}
