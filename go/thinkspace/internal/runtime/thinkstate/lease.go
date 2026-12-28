package thinkstate

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	EnvRuntimeFile = "THINKSPACE_RUNTIME_FILE"
	EnvHomeDir     = "THINKSPACE_HOME"
)

// ServerLease advertises the active ThinkSpace host control server's loopback HTTP address
// and bearer registration token so host plugins can self-register across Windows, macOS, and Linux.
type ServerLease struct {
	InstanceID  string `json:"instance_id"`
	PID         int    `json:"pid"`
	Port        int    `json:"port"`
	HTTPURL     string `json:"http_url"`
	PingURL     string `json:"ping_url"`
	RegisterURL string `json:"register_url"`
	Token       string `json:"token"`
	StartedAt   string `json:"started_at"`
}

// DefaultRuntimeFilePath resolves the OS-native per-user config location for server.json:
// - Windows: %AppData%\thinkspace\server.json
// - macOS:   ~/Library/Application Support/thinkspace/server.json
// - Linux:   $XDG_CONFIG_HOME/thinkspace/server.json (or ~/.config/thinkspace/server.json)
func DefaultRuntimeFilePath() (string, error) {
	if explicit := strings.TrimSpace(os.Getenv(EnvRuntimeFile)); explicit != "" {
		return filepath.Clean(explicit), nil
	}
	if homeOverride := strings.TrimSpace(os.Getenv(EnvHomeDir)); homeOverride != "" {
		return filepath.Join(filepath.Clean(homeOverride), "server.json"), nil
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolving user config dir: %w", err)
	}
	return filepath.Join(cfgDir, "thinkspace", "server.json"), nil
}

// ListenPreferredOrDynamic attempts to bind host:preferredPort (or :0 directly when preferredPort == 0),
// falling back atomically to host:0 if preferredPort is already in use.
func ListenPreferredOrDynamic(host string, preferredPort int) (net.Listener, int, error) {
	bindHost := strings.TrimSpace(host)
	if preferredPort > 0 {
		ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", bindHost, preferredPort))
		if err == nil {
			return ln, ln.Addr().(*net.TCPAddr).Port, nil
		}
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("%s:0", bindHost))
	if err != nil {
		return nil, 0, fmt.Errorf("binding dynamic TCP listener: %w", err)
	}
	return ln, ln.Addr().(*net.TCPAddr).Port, nil
}

func randomHexToken(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// WriteServerLease atomically writes server.json with 0600 permissions and returns the lease
// plus an idempotent cleanup callback to remove the file on shutdown.
func WriteServerLease(path string, port int) (ServerLease, func(), error) {
	if strings.TrimSpace(path) == "" {
		resolved, err := DefaultRuntimeFilePath()
		if err != nil {
			return ServerLease{}, nil, err
		}
		path = resolved
	}

	instanceID, err := randomHexToken(16)
	if err != nil {
		return ServerLease{}, nil, fmt.Errorf("generating instance_id: %w", err)
	}
	token, err := randomHexToken(32)
	if err != nil {
		return ServerLease{}, nil, fmt.Errorf("generating registration token: %w", err)
	}

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	lease := ServerLease{
		InstanceID:  instanceID,
		PID:         os.Getpid(),
		Port:        port,
		HTTPURL:     baseURL,
		PingURL:     baseURL + "/plugins/ping",
		RegisterURL: baseURL + "/plugins/register",
		Token:       token,
		StartedAt:   time.Now().UTC().Format(time.RFC3339),
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return ServerLease{}, nil, fmt.Errorf("creating runtime lease dir: %w", err)
	}

	payload, err := json.MarshalIndent(lease, "", "  ")
	if err != nil {
		return ServerLease{}, nil, err
	}
	payload = append(payload, '\n')

	tmpFile, err := os.CreateTemp(dir, ".server-*.tmp")
	if err != nil {
		return ServerLease{}, nil, err
	}
	tmpName := tmpFile.Name()
	_ = tmpFile.Chmod(0600)
	if _, wErr := tmpFile.Write(payload); wErr != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
		return ServerLease{}, nil, wErr
	}
	if cErr := tmpFile.Close(); cErr != nil {
		_ = os.Remove(tmpName)
		return ServerLease{}, nil, cErr
	}

	maxRetries := 1
	if runtime.GOOS == "windows" {
		maxRetries = 10
	}
	var renameErr error
	for i := 0; i < maxRetries; i++ {
		if renameErr = os.Rename(tmpName, path); renameErr == nil {
			break
		}
		time.Sleep(time.Duration(i+1) * time.Millisecond)
	}
	if renameErr != nil {
		_ = os.Remove(tmpName)
		return ServerLease{}, nil, renameErr
	}

	cleanup := func() {
		raw, rErr := os.ReadFile(path)
		if rErr != nil {
			return
		}
		var current ServerLease
		if json.Unmarshal(raw, &current) == nil && current.InstanceID == lease.InstanceID {
			_ = os.Remove(path)
		}
	}
	return lease, cleanup, nil
}