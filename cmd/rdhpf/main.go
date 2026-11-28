package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sort"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/tomaszpeksa/remote-docker-host-port-forwarder/internal/config"
	"github.com/tomaszpeksa/remote-docker-host-port-forwarder/internal/docker"
	"github.com/tomaszpeksa/remote-docker-host-port-forwarder/internal/instancepath"
	"github.com/tomaszpeksa/remote-docker-host-port-forwarder/internal/logging"
	"github.com/tomaszpeksa/remote-docker-host-port-forwarder/internal/manager"
	"github.com/tomaszpeksa/remote-docker-host-port-forwarder/internal/reconcile"
	"github.com/tomaszpeksa/remote-docker-host-port-forwarder/internal/socket"
	"github.com/tomaszpeksa/remote-docker-host-port-forwarder/internal/ssh"
	"github.com/tomaszpeksa/remote-docker-host-port-forwarder/internal/state"
	"github.com/tomaszpeksa/remote-docker-host-port-forwarder/internal/statefile"
	"github.com/tomaszpeksa/remote-docker-host-port-forwarder/internal/status"
)

var (
	// Version information (set by build)
	version = "dev"
	commit  = "unknown"
	date    = "unknown"
)

func main() {
	if executeCommand(context.Background()) != nil {
		os.Exit(1)
	}
}

func executeCommand(ctx context.Context) error {
	err := rootCmd.ExecuteContext(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", cliErrorMessage(err))
	}
	return err
}

var rootCmd = &cobra.Command{
	Use:   "rdhpf",
	Short: "Remote Docker Host Port Forwarder",
	Long: "rdhpf automatically forwards published container ports from a remote Docker host \n" +
		"to your local machine via SSH.\n\n" +
		"When a container starts with published ports, rdhpf detects it and establishes \n" +
		"SSH port forwards so you can access the services on localhost.",
	SilenceUsage:  true,
	SilenceErrors: true,
}

var runCmd = &cobra.Command{
	Use:   "run",
	Short: "Run the port forwarder",
	Long: `Start the port forwarding manager. This will:
  1. Establish an SSH ControlMaster connection to the remote host
  2. Subscribe to Docker events on the remote host
  3. Automatically forward published container ports to localhost
  4. Continue running until interrupted (Ctrl+C)`,
	RunE: runMain,
}

var (
	flagHost     string
	flagLogLevel string
	flagTrace    bool
	flagFormat   string
)
var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show status of active port forwards",
	Long: "Display the current status of all active port forwards.\n\t\n" +
		"This command reads the local status socket or a stored snapshot.\n" +
		"Stored active state does not verify that rdhpf or application traffic is running.",
	RunE: runStatus,
}

func init() {
	// Add commands to root
	rootCmd.AddCommand(runCmd)
	rootCmd.AddCommand(statusCmd)

	// Add version command
	rootCmd.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print version information",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Printf("rdhpf %s (commit: %s, built: %s)\n", version, commit, date)
		},
	})

	// Run command flags
	runCmd.Flags().StringVar(&flagHost, "host", "", "SSH host in format ssh://user@host (required)")
	runCmd.Flags().StringVar(&flagLogLevel, "log-level", "info", "Log level (trace, debug, info, warn, error)")
	runCmd.Flags().BoolVar(&flagTrace, "trace", false, "Enable trace mode (maximum verbosity)")

	// Mark required flags
	if err := runCmd.MarkFlagRequired("host"); err != nil {
		panic(fmt.Sprintf("failed to mark host flag as required: %v", err))
	}

	// Status command flags
	statusCmd.Flags().StringVar(&flagHost, "host", "", "SSH host in format ssh://user@host (required)")
	statusCmd.Flags().StringVar(&flagFormat, "format", "table", "Output format: table, json, yaml")

	// Mark required flags
	if err := statusCmd.MarkFlagRequired("host"); err != nil {
		panic(fmt.Sprintf("failed to mark host flag as required: %v", err))
	}
}
func runMain(cmd *cobra.Command, args []string) error {
	// Capture environment exactly once, before any owner, command or worker.
	envLevel, envLabels, envWatchdogIdle := os.Getenv("RDHPF_LOG_LEVEL"), os.Getenv("RDHPF_ENABLE_LABEL_PORTS"), os.Getenv("RDHPF_WATCHDOG_IDLE")
	cfg, level, err := resolveRunConfig(flagHost, flagLogLevel, cmd.Flags().Changed("log-level"), flagTrace, envLevel, envLabels, envWatchdogIdle)
	if err != nil {
		return err
	}

	logger := withShutdownProofLogger(logging.NewLogger(level))
	logger.Info("rdhpf starting")

	// Create context with signal handling
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Setup signal handling
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	joinSignals := startSignalWorker(ctx, cancel, sigChan, logger)
	deadline, err := run(ctx, cfg, logger)
	signal.Stop(sigChan)
	cancel()
	joinSignals()
	err = checkShutdownDeadline(deadline, err)
	if err != nil && !cancellationOnly(err) {
		logger.Error("fatal error", "error", "application stopped with an error")
		return err
	}

	logger.Info("rdhpf stopped")
	return nil
}

type cleanupFailure struct{ cause error }

func (e *cleanupFailure) Error() string { return "shutdown cleanup failed" }
func (e *cleanupFailure) Unwrap() error { return e.cause }

func checkShutdownDeadline(deadline time.Time, err error) error {
	if !deadline.IsZero() && !time.Now().Before(deadline) {
		return errors.Join(err, &cleanupFailure{cause: context.DeadlineExceeded})
	}
	return err
}

// Cancellation is graceful only when every wrapped/joined cause is cancellation
// and none is a cleanup failure. errors.Is alone would hide mixed failures.
func cancellationOnly(err error) bool {
	if err == nil {
		return false
	}
	switch err.(type) {
	case *cleanupFailure, *manager.ShutdownError:
		return false
	}
	if err == context.Canceled {
		return true
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		if len(causes) == 0 {
			return false
		}
		for _, cause := range causes {
			if !cancellationOnly(cause) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return cancellationOnly(wrapped.Unwrap())
	}
	return false
}

func startSignalWorker(ctx context.Context, cancel context.CancelFunc, signals <-chan os.Signal, logger *slog.Logger) func() {
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
		case sig := <-signals:
			cancel()
			logger.Info("received signal, shutting down", "signal", sig.String())
		}
	}()
	return func() { <-done }
}

func run(ctx context.Context, cfg *config.Config, logger *slog.Logger) (deadline time.Time, runErr error) {
	owner, err := instancepath.Acquire(cfg.Host)
	if err != nil {
		return time.Time{}, err
	}
	defer func() {
		if err := owner.Close(); err != nil {
			runErr = errors.Join(runErr, &cleanupFailure{cause: err})
		}
		runErr = checkShutdownDeadline(deadline, runErr)
	}()
	// 1. Create SSH Master
	logger.Info("establishing SSH ControlMaster connection")
	sshMaster, err := ssh.NewMaster(cfg.Host, logger)
	if err != nil {
		return time.Time{}, fmt.Errorf("failed to create SSH master: %w", err)
	}

	// 2. Every operation uses this Master's stable private endpoint.
	controlPath := sshMaster.ControlPath()

	// 3. Create Docker event reader
	eventReader := docker.NewEventReader(cfg.Host, controlPath, logger)

	// 4. Create shared state and history
	stateManager := state.NewState()
	history := state.NewHistory()

	// 5. Create reconciler
	reconciler := reconcile.NewReconciler(stateManager, history, logger)

	// 6. Create manager
	mgr := manager.NewManager(
		cfg,
		eventReader,
		reconciler,
		sshMaster,
		stateManager,
		history,
		logger,
	)

	// Register the single final owner before Open can launch a child.
	defer func() {
		var cleanupErr error
		deadline, cleanupErr = mgr.Shutdown()
		if cleanupErr != nil && !errors.Is(runErr, cleanupErr) {
			runErr = errors.Join(runErr, cleanupErr)
		}
	}()
	bindShutdownProof(logger, mgr)
	if err := mgr.Open(ctx); err != nil {
		return time.Time{}, fmt.Errorf("failed to open SSH master: %w", err)
	}
	logger.Info("SSH ControlMaster established")
	logger.Info("starting manager")
	return time.Time{}, mgr.Run(ctx, owner)
}

func runStatus(cmd *cobra.Command, args []string) error {
	// Validate host format
	if flagHost == "" {
		return fmt.Errorf("--host is required")
	}

	// Validate format
	validFormats := map[string]bool{"table": true, "json": true, "yaml": true}
	if !validFormats[flagFormat] {
		return &cliGuidance{message: "invalid format (valid: table, json, yaml)"}
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
	defer cancel()

	// Observe the socket or stored snapshot within one shared budget.
	forwards, err := getActiveForwards(ctx, flagHost)
	if err != nil {
		return &cliGuidance{message: "status snapshot unavailable or invalid", cause: err}
	}

	// Sort by most recent activity (current forwards first, then by most recent end time for history)
	sort.Slice(forwards, func(i, j int) bool {
		// Current forwards always come before history
		if !forwards[i].IsHistory && forwards[j].IsHistory {
			return true
		}
		if forwards[i].IsHistory && !forwards[j].IsHistory {
			return false
		}

		// Within same type, sort by most recent activity
		// For current forwards, use duration (shorter = more recent)
		// For history, use EndedAt (more recent = later)
		if forwards[i].IsHistory {
			if forwards[i].EndedAt != nil && forwards[j].EndedAt != nil {
				return forwards[i].EndedAt.After(*forwards[j].EndedAt)
			}
			return false
		}
		// For current forwards, shorter duration = more recent
		return forwards[i].Duration < forwards[j].Duration
	})

	// Format and display output
	var output string
	switch flagFormat {
	case "json":
		output = status.FormatJSON(forwards)
	case "yaml":
		output = status.FormatYAML(forwards)
	default: // table
		output = status.FormatTable(forwards)
	}

	fmt.Print(output)
	return nil
}

// getActiveForwards queries status via socket or state file
func getActiveForwards(ctx context.Context, host string) ([]status.Forward, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	client, err := socket.NewClient(host)
	if err != nil {
		return nil, errors.New("status socket unavailable")
	}
	snapshot, socketErr := client.GetStatusContext(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if socketErr == nil {
		return convertSnapshotToForwards(snapshot), nil
	}
	absent := errors.Is(socketErr, os.ErrNotExist) || errors.Is(socketErr, syscall.ECONNREFUSED)
	reader, err := statefile.NewReader(host)
	if err != nil {
		return nil, errors.New("status file unavailable")
	}
	snapshot, err = reader.ReadContext(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		if os.IsNotExist(err) && absent {
			return []status.Forward{}, nil
		}
		return nil, errors.New("status snapshot unavailable or invalid")
	}

	// Check staleness
	if snapshot.IsStale() {
		age := time.Since(snapshot.UpdatedAt)
		fmt.Fprintf(os.Stderr, "Warning: stale state is %v old; rdhpf is not verified running\n",
			age.Round(time.Second))
	}

	return convertSnapshotToForwards(snapshot), nil
}

// convertSnapshotToForwards converts state file snapshot to status forwards
func convertSnapshotToForwards(snapshot *statefile.StateFile) []status.Forward {
	// Combine current forwards and history
	allForwards := make([]status.Forward, 0, len(snapshot.Forwards)+len(snapshot.History))

	// Add current forwards
	for _, f := range snapshot.Forwards {
		allForwards = append(allForwards, status.Forward{
			ContainerID: f.ContainerID,
			LocalPort:   f.Port,
			RemotePort:  f.Port,
			State:       f.Status,
			Duration:    time.Since(f.CreatedAt),
			Reason:      f.Reason,
			IsHistory:   false,
		})
	}

	// Add history entries
	for _, h := range snapshot.History {
		// Determine display status based on final status
		displayStatus := "stopped"
		if h.FinalStatus == "conflict" {
			displayStatus = "conflict"
		}

		allForwards = append(allForwards, status.Forward{
			ContainerID: h.ContainerID,
			LocalPort:   h.Port,
			RemotePort:  h.Port,
			State:       displayStatus,
			Duration:    h.EndedAt.Sub(h.StartedAt),
			Reason:      h.EndReason,
			IsHistory:   true,
			EndedAt:     &h.EndedAt,
		})
	}

	return allForwards
}
