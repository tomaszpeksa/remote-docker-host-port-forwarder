# User Guide: Remote Docker Host Port Forwarder (rdhpf)

This guide helps you install, configure, and use rdhpf for remote Docker development and CI.

- [Getting Started](#getting-started)
- [Core Concepts](#core-concepts)
- [Common Workflows](#common-workflows)
- [Configuration Reference](#configuration-reference)
- [Advanced Usage](#advanced-usage)
- [Best Practices](#best-practices)
- [See Also](#see-also)

## Getting Started

### Prerequisites

- Local machine with OpenSSH client (ssh) on PATH
- Remote Docker host reachable over SSH (ssh://user@host) with key-based auth
- Docker installed on the remote host
- Optional: Go 1.27.4+ to build from source; new macOS binaries require macOS 13+.
  Repository development uses the pinned [project tools](../CONTRIBUTING.md#initial-setup).

### Install

#### Homebrew (macOS/Linux) - Recommended

```bash
# Add the tap (first time only)
brew tap tomaszpeksa/tap

# Install rdhpf
brew install --formula rdhpf

# Or in one command
brew install --formula tomaszpeksa/tap/rdhpf

# Verify installation
rdhpf version
```

The formula installs prebuilt binaries, so Go is not required. See the
[upgrade and OS security notes](homebrew.md#upgrading) before replacing an
existing installation. If binary-formula packaging causes problems, the fallback
plan is a source-built formula with Homebrew-managed build dependencies.

#### Pre-built Binaries

Download from [GitHub Releases](https://github.com/tomaszpeksa/remote-docker-host-port-forwarder/releases):

```bash
# Linux/macOS
tar xzf rdhpf_*.tar.gz
sudo mv rdhpf /usr/local/bin/

# Windows - extract zip and add to PATH
```

#### From Source (Go 1.27.4+)

```bash
go install github.com/tomaszpeksa/remote-docker-host-port-forwarder/cmd/rdhpf@latest
```

### First run

```bash
rdhpf run --host ssh://user@remote-host
```
- Keep this terminal running; press Ctrl+C to stop gracefully
- In another terminal you can connect to forwarded services on 127.0.0.1:PORT

Observe local status:
```bash
rdhpf status --host ssh://user@remote-host
```

### Status observations and history

`rdhpf status` reads the local status socket first, then falls back to its state
file. It does not contact SSH or Docker and does not probe application traffic.
The command shares one five-second observation budget; the socket attempt uses
at most one second, leaving the remaining time for the file and its reader lock.
Cancellation, an unavailable lock, unreadable/corrupt data, unsupported snapshot
version or a snapshot for a different host returns exit 1 with a safe diagnostic.
Only an absent/refused socket together with an absent file returns empty status
and exit 0 (`forwards: []` in structured output).

Valid stored snapshots remain visible, including those older than ten seconds.
Stale files produce a stderr warning that rdhpf is not verified running, while
still returning exit 0. Stored `active` describes the last observation, not a
liveness guarantee. Use a fresh request to the forwarded application to verify
traffic. JSON/YAML output retains the existing structure without warning fields.

History retains the most recent 100 inserted entries for less than one hour;
entries expire at exactly one hour even when there are no new insertions. Table
STARTED is time since the original start and ENDED is time since termination.
Structured history duration is the completed lifetime (end minus start); current
forward duration is time since creation. Shutdown consumes actual history once
after retirement and joins publishers; snapshots are not persistent recovery state.

### Event health probe target

The event watchdog now sends its Docker ping through the configured application
`--host` and owned SSH control path, with inherited OpenSSH trust and
`BatchMode=yes`, including missing-mux fallback. Local `DOCKER_HOST`,
`DOCKER_CONTEXT` and Docker TLS/socket settings no longer select the ping daemon;
the remote Docker environment is the same one used for discovery and events.

The command remains `docker run --rm --name rdhpf-ping-<unique> --label
rdhpf.health-check=true alpine:latest echo works`. If the image is missing, Docker
may pull it. Normal `--rm` removes the completed container, but interruption or
network loss can leave remote resources; local SSH completion does not prove
remote removal. The application does not sweep health-check labels.

Monitoring arms once when Manager starts monitoring in `Run`, not at construction
or during earlier CLI SSH startup. Every ten seconds it checks the time since the
last **successfully handled start/die/stop event** or its own last stream restart:
below 5 minutes no probe is needed; from 5 to below 10 minutes it may start one
probe; at 10 minutes or more it restarts the Docker event stream. A restart keeps
the SSH connection and every forward, and the inventory pass that follows adds
or removes forwards for containers that changed during the silence. If three
consecutive restarts bring no successfully handled event, the next stall initiates
fatal cancellation. A successful event resets the count. Other stream retries do
not reset this clock. Incoming starts whose inspections fail do not count as
health; successful probes, inventories and SSH checks do not count either.

One asynchronous probe is owned until completion, with a fixed deadline at its
launch-time health horizon (window start plus 10 minutes), shortened by
parent cancellation/deadlines. Later events do not extend that attempt. Probe
failure alone is not fatal, and blocked execution or completion cannot delay the
watchdog's restart or cancellation decision. Missing processing through every
restart can terminate otherwise useful forwarding. This bounds action initiation under ordinary scheduling, not
whole-process exit: cleanup and owned-child joins can take longer. If cleanup
completes, watchdog failure reaches the CLI as exit status 1.

The application no longer reads `SSH_TEST_KEY_PATH`. Configure authentication
with OpenSSH `IdentityFile` or an agent; the variable remains optional only for
test-fixture commands, not shipped application policy.

### Stopping the tool

Press Ctrl+C to stop gracefully. The tool responds to SIGINT and SIGTERM signals.

```bash
# Ctrl+C or:
kill <rdhpf_pid>
```

Shutdown stops automatic recovery and retires the owned SSH child before releasing
publisher ownership. Individual checks and termination attempts have time limits,
but shutdown has **no total deadline** and is not guaranteed to finish within two
seconds. If child retirement cannot be proved, rdhpf retains the admission lock
and retries cleanup; see [shutdown awaiting owned-child retirement](troubleshooting.md#shutdown-awaiting-owned-child-retirement).
Containers continue running (rdhpf never affects container lifecycle).

**Important:** Do NOT use `kill -9` as a cleanup shortcut. It bypasses cleanup and
may leave the SSH child, its forwards and its private directory behind. A new
instance does not adopt or sweep those resources.

### Configuration basics

- Host is required: `--host ssh://user@host`
- Mode: Auto-discovery forwards all published container ports
- Logging: `--log-level info|debug|trace` or `RDHPF_LOG_LEVEL`

## Core Concepts

### Port forwarding model

- Local bind: `127.0.0.1:PORT`
- Remote target: `127.0.0.1:PORT` on the remote Docker host
- Only published host ports are forwarded; exposed-only ports are ignored

### Event-driven forwarding

- Listens to Docker container events over SSH and reconciles forwards automatically
- Automatically establishes and tears down SSH tunnels as containers start and stop

### SSH ControlMaster multiplexing

- A foreground SSH child is directly owned (`ControlMaster=yes`, `ForkAfterAuthentication=no`, `ControlPersist=no`)
- Keep-alives maintain connectivity; health monitor recreates session on failure

### State and reconciliation

- Desired vs actual: the reconciler computes add/remove actions to converge state
- Container-batched operations: all of a container's ports are added/removed together
- Last event wins: newer events supersede previous bindings during churn

## Common Workflows

### Remote development with Docker Compose

docker-compose.yml example:
```yaml
services:
  web:
    image: nginx
    ports:
      - "8080:80"
  db:
    image: postgres
    environment:
      - POSTGRES_PASSWORD=dev
    ports:
      - "5432:5432"
```
Run rdhpf:
```bash
rdhpf run --host ssh://user@remote-host
```
Access services:
- http://127.0.0.1:8080
- `psql -h 127.0.0.1 -p 5432 -U postgres postgres`

### Database containers

Access databases running in Docker containers with published ports:
```bash
# PostgreSQL container
rdhpf run --host ssh://db.example.com
psql -h 127.0.0.1 -p 5432 -U myuser mydb
```

### One active publisher per status directory

**Breaking change for concurrent runs:** Only one `rdhpf run` may use the same
actual `HOME/.rdhpf` directory at a time, even for different SSH targets. A duplicate
fails before SSH startup or status changes. Directory aliases share admission. This is normally one instance per
local user, not machine-wide cross-user exclusion. Distinct directories do not
share admission, but their local forwarding ports can still conflict.

The persistent `HOME/.rdhpf/owner.lock` must not be deleted or replaced. Ownership
requires local Linux/macOS storage; network/shared/FUSE filesystems are outside
this contract. **Before upgrading, stop all old-version publishers using that
directory and wait for their shutdown to complete**: they do not honor the lock
and cannot be fenced by the new version. Status filenames, target selection and
output schemas are unchanged.

SSH uses a short private directory per Master, with one stable socket path across
connection recovery. Other instances and cleanup tools must leave active
namespaces (including ancestor paths and lock files) alone. Permissions and
random names do not protect against malicious same-UID namespace replacement.
Normal cleanup removes the owned SSH directory; forced parent termination may
leave it and an SSH child behind. Recovery from an SSH-child crash while the
parent remains alive is separate and automatic.

## Configuration Reference

### CLI flags (rdhpf run)

- `--host` string (required): SSH host in format `ssh://user@host`
- `--log-level` string (default: `info`): `trace`, `debug`, `info`, `warn`, `error`
- `--trace` (boolean): select trace above environment/level flags; false forces nothing

### CLI flags (rdhpf status)

- `--host` string (required): SSH host in format `ssh://user@host`
- `--format` string (default: `table`): `table`, `json`, `yaml`

### Environment variables

- `RDHPF_LOG_LEVEL=debug`
- `RDHPF_ENABLE_LABEL_PORTS=1` (optional; see below)
- `RDHPF_WATCHDOG_IDLE=30s` (for tests only): shortens the event watchdog's idle
  window; the stream restarts after twice that. Unset or empty means 5 minutes.
  Values that are not a positive Go duration fail.

Log precedence is true trace > nonempty environment > supplied flag/default INFO.
All supplied levels must be valid, including shadowed inputs. Existing names are
case-insensitive without trimming. Empty environment is absent; explicitly empty
`--log-level` is invalid. Environment is captured once before resource acquisition.
There is no `RDHPF_HOST` environment setting; use `--host`.

### Label port hints

Label hints are opt-in: `RDHPF_ENABLE_LABEL_PORTS` unset/empty/`0` means off, `1`
means on, and any other value fails startup without trimming. The resolved choice
applies to both event inspection and inventory; later environment changes do not
alter it. Programmatic Config values are authoritative; validation is pure.

A label `rdhpf.forward.8080=80` hints at SSH-side `localhost:8080`, not container
port 80. Values are ignored, and the service may be unrelated to the labeled
container. The current inspection fallback runs when no host ports were extracted
from HostConfig.PortBindings; it does not yet certify runtime endpoint identity
or absence of unsupported/malformed publications. Do not rely on labels to bypass
that limitation or to discover container-network endpoints.

### Exit codes

- `0`: normal termination
- `non-zero`: unrecoverable error reported in logs

### SSH trust and noninteractive authentication

rdhpf inherits OpenSSH's configured user/global known-host sources and host-key
checking policy. It no longer forces `accept-new` or discards user pins through
`/dev/null`. With the default `ask` policy, an unknown host fails noninteractively:
verify and provision its public host key before running rdhpf. If you deliberately
configure `StrictHostKeyChecking accept-new`, OpenSSH can enroll unknown keys in
your configured writable known-host file and reuse them on later connections.

Every application SSH launch forces `BatchMode=yes`, including commands that can
fall back to a fresh connection when a multiplexing socket is missing. Provide a
usable identity or already-unlocked agent; SSH password, key-passphrase and host-key
confirmation prompts are disabled. This does not control arbitrary UI or side
effects of operator-configured external helpers, agents or security-key providers.
Aliases, configured identities and URL user/port precedence remain unchanged.

Your explicitly weaker checking policy and alternate authorities (global files,
CAs, DNS verification or KnownHostsCommand) remain meaningful. A user pin is not an
unconditional veto over every other configured authority. Configure these inputs
only from sources you trust; the destination option boundary is not a general SSH
configuration or remote-shell sanitizer.

### SSH configuration requirements

- Key-based authentication via ssh-agent or private key
- Known host key present; StrictHostKeyChecking is enabled by default
- OpenSSH client available on PATH

## Advanced Usage

### Debug and trace logging

```bash
rdhpf run --host ssh://user@host --log-level debug
rdhpf run --host ssh://user@host --trace
```
Logs use omission-first summaries, not a generic redaction filter. At every level,
including trace, producers omit hosts/users/IPs/control paths, arbitrary payloads,
wrapped error text and captured child output. The foreground SSH child writes its
stderr to the null device, without an extra copy worker. Private parsing, error
classification and owned-child joins remain intact.

Safe operation/outcome, exit status, timing/counts, ports/PIDs and fixed conflict
guidance remain. Docker ID prefixes appear only at the fixed Docker-result decode
boundary with canonical full-ID shape; generic Manager IDs are omitted. Trace is
still level -8, but currently emits the same production content as debug: no extra
payload, goroutine or correlation instrumentation is promised.

This intentionally loses detailed SSH/Docker explanations. Use normal external
SSH/Docker commands privately when needed, and review their output before sharing.
Diagnostics are not anonymous. Full functional status identities and schema are
unchanged, and previously saved logs/history are not rewritten.

### Performance tuning

Ensure local ports are free; conflicts cause backoff retries.

### Run as a systemd service

Create `/etc/systemd/system/rdhpf.service`:
```ini
[Unit]
Description=rdhpf - Remote Docker Host Port Forwarder
After=network.target

[Service]
Type=simple
User=youruser
ExecStart=/usr/local/bin/rdhpf run --host ssh://user@dockerhost
Restart=always
RestartSec=10

[Install]
WantedBy=multi-user.target
```

Enable and start:
```bash
sudo systemctl daemon-reload
sudo systemctl enable rdhpf
sudo systemctl start rdhpf
```

### CI integration example (GitHub Actions)

```yaml
- name: Start port forwarder
  run: nohup rdhpf run --host ssh://user@host & echo $! > rdhpf.pid
- name: Run tests
  run: make test
- name: Show status
  run: rdhpf status --host ssh://user@host --format json
- name: Stop port forwarder
  if: always()
  run: kill $(cat rdhpf.pid) || true
```

## Best Practices

### Security

- rdhpf binds only on `127.0.0.1` by design
- Do not weaken SSH host key checking in production
- Logs omit sensitive diagnostic inputs, but are not anonymous; review before sharing

### Monitoring

- Use `rdhpf status` to observe forwards; use a fresh application request to verify traffic
- On failures, run with `--log-level debug` or `--trace`

## See Also

- Main README: ../README.md
- Troubleshooting: ./troubleshooting.md
- CI/CD: ./ci-cd.md
- Architecture: ./architecture.md
