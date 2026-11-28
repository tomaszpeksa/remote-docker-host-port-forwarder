package manager

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tomaszpeksa/remote-docker-host-port-forwarder/internal/config"
	"github.com/tomaszpeksa/remote-docker-host-port-forwarder/internal/ssh"
)

func TestNewManagerWatchdogWindows(t *testing.T) {
	for _, tc := range []struct {
		name        string
		idle        time.Duration
		wantIdle    time.Duration
		wantStalled time.Duration
	}{
		{"default", 0, 5 * time.Minute, 10 * time.Minute},
		{"test override", 30 * time.Second, 30 * time.Second, time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			master, err := ssh.NewMaster("ssh://owned-fixture.invalid", logger)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, master.Close()) })
			m := NewManager(&config.Config{Host: "ssh://owned-fixture.invalid", WatchdogIdle: tc.idle}, nil, nil, master, nil, nil, logger)
			require.Equal(t, tc.wantIdle, m.watchdog.idleThreshold)
			require.Equal(t, tc.wantStalled, m.watchdog.stallAfter)
		})
	}
}
