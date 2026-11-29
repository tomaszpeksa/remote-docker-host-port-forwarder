package ssh

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *testClock) Advance(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.now = c.now.Add(d) }

func useTestClock(m *Master) *testClock {
	clock := &testClock{now: time.Now()}
	m.now = clock.Now
	return clock
}

// checkGate holds each check client before it reaches the mux while armed.
type checkGate struct {
	t        *testing.T
	listener *net.UnixListener
	marker   string
}

func newCheckGate(t *testing.T, dir string) *checkGate {
	t.Helper()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, "client-gate"), Net: "unix"})
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })
	g := &checkGate{t: t, listener: listener, marker: filepath.Join(dir, "block-client")}
	t.Setenv("CHECK_CLIENT_BLOCK", g.marker)
	t.Setenv("CHECK_CLIENT_GATE", listener.Addr().String())
	return g
}

func (g *checkGate) arm()    { require.NoError(g.t, os.WriteFile(g.marker, nil, 0600)) }
func (g *checkGate) disarm() { require.NoError(g.t, os.Remove(g.marker)) }

func (g *checkGate) accept() net.Conn {
	g.t.Helper()
	require.NoError(g.t, g.listener.SetDeadline(time.Now().Add(10*time.Second)))
	held, err := g.listener.Accept()
	require.NoError(g.t, err)
	g.t.Cleanup(func() { held.Close() })
	return held
}

// heldCheck runs one EnsureAlive whose check client stays at the gate until
// the check's own deadline kills it. whileHeld runs while the client is held.
func heldCheck(t *testing.T, m *Master, g *checkGate, whileHeld func()) error {
	t.Helper()
	result := make(chan error, 1)
	go func() { result <- m.EnsureAlive(context.Background()) }()
	held := g.accept()
	defer held.Close()
	whileHeld()
	select {
	case err := <-result:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("check did not reach its deadline")
		return nil
	}
}

// Risk: a hard failure waits for the soft-failure limit, or a soft one
// replaces at once.
func TestAssociateClassifiesOwnershipFailures(t *testing.T) {
	for _, tt := range []struct {
		name  string
		fault func(t *testing.T, m *Master)
		want  error
	}{
		{"child exited", func(t *testing.T, m *Master) {
			crashFixtureMaster(t, m)
			<-m.connection.done
		}, errChildExited},
		{"socket lost", func(t *testing.T, m *Master) {
			require.NoError(t, os.Remove(m.ControlPath()))
		}, errSocketLost},
		{"socket not owned", func(t *testing.T, m *Master) {
			require.NoError(t, os.Remove(m.ControlPath()))
			foreign, err := net.Listen("unix", m.ControlPath())
			require.NoError(t, err)
			t.Cleanup(func() { foreign.Close() })
		}, errNotOwned},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, _ := masterFixture(t)
			require.NoError(t, m.Open(context.Background()))
			require.NoError(t, m.associate(context.Background()))
			tt.fault(t, m)
			require.ErrorIs(t, m.associate(context.Background()), tt.want)
		})
	}
}

// Risk: a frozen guest kills a working master, or a wedged master hides
// behind stalls.
func TestMasterStalledCheckIsNotCounted(t *testing.T) {
	m, dir := masterFixture(t)
	clock := useTestClock(m)
	m.checkTimeout = time.Second
	g := newCheckGate(t, dir)
	require.NoError(t, m.Open(context.Background()))
	original, generation := m.connection, m.generation
	g.arm()
	onTime := func() {}
	stalled := func() { clock.Advance(m.checkTimeout + masterStallSlack + time.Millisecond) }

	require.NoError(t, heldCheck(t, m, g, onTime))
	require.Equal(t, 1, original.checkFailures)
	for range 10 {
		require.NoError(t, heldCheck(t, m, g, stalled))
	}
	require.Equal(t, 1, original.checkFailures, "a stalled check neither counts nor resets")
	require.Same(t, original, m.connection)
	require.Equal(t, generation, m.generation)

	for range masterCheckFailureLimit - 2 {
		require.NoError(t, heldCheck(t, m, g, onTime))
	}
	require.Same(t, original, m.connection)
	// The successor's startup check must not be held.
	require.NoError(t, heldCheck(t, m, g, g.disarm))
	require.NotSame(t, original, m.connection, "on-time timeouts still replace a silent master")
	require.Equal(t, generation+1, m.generation)
	require.NoError(t, m.Check())
}

// Risk: a failing check client with a working master replaces it at once.
func TestMasterFailingCheckClientIsSoft(t *testing.T) {
	m, dir := masterFixture(t)
	marker := filepath.Join(dir, "fail-client")
	t.Setenv("CHECK_CLIENT_FAIL", marker)
	require.NoError(t, m.Open(context.Background()))
	original, generation := m.connection, m.generation
	for i := 1; i < masterCheckFailureLimit; i++ {
		require.NoError(t, os.WriteFile(marker, nil, 0600))
		require.NoError(t, m.EnsureAlive(context.Background()))
		require.Same(t, original, m.connection)
		require.Equal(t, i, original.checkFailures)
	}
	require.NoError(t, os.WriteFile(marker, nil, 0600))
	require.NoError(t, m.EnsureAlive(context.Background()))
	require.NotSame(t, original, m.connection)
	require.Equal(t, generation+1, m.generation)
	require.NoError(t, m.Check())
}

// Risk: hard failures get slower.
func TestMasterLostSocketReplacesAtOnce(t *testing.T) {
	m, _ := masterFixture(t)
	require.NoError(t, m.Open(context.Background()))
	original, generation := m.connection, m.generation
	require.NoError(t, os.Remove(m.ControlPath()))
	require.NoError(t, m.EnsureAlive(context.Background()))
	require.NotSame(t, original, m.connection)
	require.Equal(t, generation+1, m.generation)
	require.NoError(t, m.Check())
}

// Risk: queued ticks run checks back to back, so "consecutive" spans
// seconds instead of intervals.
func TestMonitorSpacesChecksAfterCompletion(t *testing.T) {
	m, dir := masterFixture(t)
	g := newCheckGate(t, dir)
	passed := make(chan time.Time, 8)
	m.logger = slog.New(recordHandler{Handler: slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}), handle: func(r slog.Record) {
		if r.Message == "SSH health check passed" {
			select {
			case passed <- r.Time:
			default:
			}
		}
	}})
	require.NoError(t, m.Open(context.Background()))
	g.arm()
	interval := 200 * time.Millisecond
	m.StartHealthMonitor(context.Background(), interval)
	defer m.StopHealthMonitor()
	first := g.accept()
	time.Sleep(500 * time.Millisecond) // longer than the interval, so a ticker would queue a tick
	_, err := first.Write([]byte{1})
	require.NoError(t, err)
	second := g.accept()
	started := time.Now()
	g.disarm()
	_, err = second.Write([]byte{1})
	require.NoError(t, err)
	var returned time.Time
	select {
	case returned = <-passed:
	case <-time.After(5 * time.Second):
		t.Fatal("first check did not pass")
	}
	require.GreaterOrEqual(t, started.Sub(returned), interval)
}

// Risk: a stall kills the replacement master during startup.
func TestMasterStartupCheckRetriesThroughStall(t *testing.T) {
	m, dir := masterFixture(t)
	events := masterEvents(t, dir)
	m.checkTimeout = time.Second
	g := newCheckGate(t, dir)
	g.arm()
	result := make(chan error, 1)
	go func() { result <- m.Open(context.Background()) }()
	g.accept()
	g.accept()
	g.disarm()
	select {
	case err := <-result:
		require.NoError(t, err)
	case <-time.After(20 * time.Second):
		t.Fatal("startup did not finish")
	}
	start := awaitMasterEvent(t, events, "start", 0)
	require.Equal(t, m.connection.cmd.Process.Pid, start.PID, "exactly one master started")
	require.Zero(t, m.generation)
	require.NoError(t, m.Check())
}

type recordHandler struct {
	slog.Handler
	handle func(slog.Record)
}

func (h recordHandler) Handle(_ context.Context, r slog.Record) error { h.handle(r); return nil }
