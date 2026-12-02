# tern-distrobox

Expose a [distrobox](https://distrobox.it/) container to [Tern](https://my.omp.sh/) as a
remote host: a user systemd unit runs `tern remote serve` *inside* the container, with its
own session daemon, its own UDP port, its own host key, and a Tern hosts entry that points
at the relay endpoint id.

```console
$ ./tern-distrobox install trixie
```

Tern windows then show `trixie` next to the machine's own host. Panes in that host run in
the container, with the container's `$HOME` and its own Tern session store.

## Why

`tern remote serve` fronts a *session daemon*; the daemon process owns the panes. Started
from the host, every pane belongs to the host. Started inside a distrobox container, the
container shares the host's network namespace **and** its runtime directory, so the serve
process would still find the host's daemon socket
(`$XDG_RUNTIME_DIR/tern/daemon.sock`) and hand panes to the host's daemon - panes with host
`$HOME`, host sessions, host agents.

This tool gives the container service its own `TERN_DAEMON_SOCKET`
(`$XDG_RUNTIME_DIR/tern-<container>/daemon.sock`). The container's serve process therefore
starts and owns a daemon inside the container. The socket is on the shared runtime dir so
both sides can see it; the daemon exits when idle, like the host's own.

## Requirements

- Linux host with a **user** systemd manager (the service is `~/.config/systemd/user/...`)
- `distrobox` on the host, and the container already created (`distrobox create ...`)
- Tern on the host, with the `tern remote` subcommands, plus a Tern executable that runs
  inside the container - by default the host's binary is reused when it is executable there
- Go 1.22+ to build (no third-party dependencies)

Works from the container shell too: host commands are routed through
`distrobox-host-exec`, and the host home/config dirs are resolved through
`DISTROBOX_HOST_HOME`. When that variable is unset (for example a service or an
agent started without `distrobox enter`), the tool asks the host for its home via
`distrobox-host-exec`. If the host home cannot be determined, commands that write
host-side state refuse instead of writing into the container home.

## Build

```console
$ go build -o tern-distrobox .
```

The built binary is gitignored; run the CLI from the project directory (or link it into
`~/.local/bin` yourself).

## Quick start

```console
$ ./tern-distrobox install trixie          # unit + keys + hosts entry + doctor
$ ./tern-distrobox status trixie           # unit, listener, daemon, sessions, doctor
$ ./tern-distrobox authorize-devices trixie   # add devices paired after install (e.g. a phone)
$ ./tern-distrobox uninstall trixie        # stop/remove unit + hosts entry
```

`install` prints every step it takes:

```text
container  trixie: user nghianh, home /home/nghianh
listen     [::]:8377 (UDP)
state      /home/nghianh/.config/tern
tern       /home/nghianh/.local/bin/tern (host: /home/nghianh/.local/bin/tern)
client key /home/nghianh/.ssh/id_ed25519.pub (added)
devices    2 Tern device key(s) added
host key   SHA256:...
unit       /home/nghianh/.config/systemd/user/tern-trixie.service
service    tern-trixie.service restarted
hosts      /home/nghianh/.config/tern/hosts: added nghianh@<endpoint-id> -> trixie
relay      nghianh@<endpoint-id> (through https://my.omp.sh/)
doctor
...
```

### Install flags

| Flag | Default | Meaning |
|---|---|---|
| `--port N` | first free UDP port from 8377 | UDP port for the container service |
| `--listen A` | `[::]` | Listen address; `host:port` is accepted and the port part wins over `--port` when `--port` is unset |
| `--user NAME` | container login user (`id -un`) | User shown in the host address and used for relay auth |
| `--key PATH` | first of `~/.ssh/id_{ed25519,ecdsa,rsa}.pub` | Client public key to authorize in the container; Tern device keys from `~/.ssh/authorized_keys` are always added too |
| `--tern PATH` | host Tern if executable inside, else container `PATH` | Tern binary the service runs |
| `--no-start` | off | Write the unit and hosts entry, don't start the service (no endpoint id, no doctor) |

Flags and the container name may appear in any order. Re-running `install` is safe: it
reuses the port of a running install, keeps existing authorized keys (the key set is
additive), regenerates the unit from the same template, verifies systemd loaded that file,
stops the old service plus any stale serve, reconciles the hosts entry by name, and re-runs
trust and doctor.

## Commands

| Command | Does |
|---|---|
| `install <container> [flags]` | Write container state (host key, client key, Tern device keys), the user unit `tern-<container>.service`, the Tern hosts entry and pinned host key, reconcile the hosts entry by container name, then run `tern remote doctor`. |
| `status <container>` | Unit state, listener, host key fingerprint, authorized Tern device keys, relay address, daemon socket and its sessions, doctor output. Re-reads and persists a missing relay endpoint, reconciles the hosts entry, and warns when the unit on disk differs from the registry. Exits non-zero if doctor fails. |
| `authorize-devices <container> [--key FILE]` | Add device keys paired after install to the container's `authorized_keys` (additive). Default source is the host's `~/.ssh/authorized_keys`, limited to Tern-paired device keys; `--key FILE` copies every key in that file. |
| `uninstall <container> [--purge]` | Disable and remove the unit (and the legacy `tern-<container>-daemon.service`), reload systemd, remove the hosts entries for the container (by address and by name) and the registry entry. `--purge` also deletes the container-side service state. |

Set `TERN_CONFIG_DIR` to point at a non-default Tern config dir on the host.

## What install does

1. Reads the container's user, `$HOME`, and Tern state dir (`$HOME/.config/tern`, honoring
   `XDG_CONFIG_HOME`), and resolves the Tern executable inside.
2. Picks the UDP port: `--port` when free (or already this install's), else the previous
   port, else the first free port from 8377. Validates that it can bind.
3. Creates `$HOME/.config/tern` (mode 0700) in the container, and **adds** the client key
   plus every Tern device key in the host's `~/.ssh/authorized_keys` to `authorized_keys`
   (mode 0600) without dropping keys already there. The device keys matter: Tern's app
   authenticates as `tern-paired`, not with your `id_*.pub`, so a doctor pass alone does
   not prove a window can log in. Devices paired after the install need
   `authorize-devices`.
4. Generates the host key with `tern remote host-key --state-dir ...` (the key persists).
5. Writes and enables `tern-<container>.service`; starts/restarts it unless `--no-start`.
   After `daemon-reload` it checks systemd's `FragmentPath` for the unit and refuses to
   manage a unit loaded from anywhere else. The restart stops the loaded unit, pkills a
   serve left by an install with another `--listen` (matched by the `--state-dir` argument),
   and starts once. The unit runs `distrobox enter -T -n <container> -- env
   TERN_DAEMON_SOCKET=... tern remote serve --user --listen ... --state-dir ...
   --authorized-keys ...`, with `Restart=always` and `WorkingDirectory=<container $HOME>`.
6. Unless `--no-start`, reads the relay endpoint id from the service journal (20 tries,
   500 ms apart). Reconciles the Tern hosts entry **by container name**: it drops every
   other entry for that name (old addresses, a loopback fallback, duplicates) and upserts
   `<user>@<endpoint-id>\t<container>` when the endpoint is known, else the loopback entry.
   `status` replaces the loopback address once the id appears.
7. Saves the registry. Unless `--no-start`, pins the host key with `tern remote trust` and
   runs `tern remote doctor` (20 attempts, 500 ms apart, 45 s per attempt and 3 min total,
   so a hung doctor fails instead of blocking install forever).

## State and files

| Path | What |
|---|---|
| `~/.config/systemd/user/tern-<container>.service` | Generated user unit. Re-run `install` instead of editing it. |
| `~/.config/tern-distrobox/<container>.json` | Registry: container, user, home, state dir, key path, tern binary, port, listen, socket dir, endpoint id, unit, host tern (mode 0600). |
| `~/.config/tern/hosts` | Tern hosts file (or `$TERN_CONFIG_DIR/hosts`). One tab-separated `<address>\t<name>` per line. |
| `<container $HOME>/.config/tern/` | Container-side service state: `authorized_keys` and the host key. |
| `$XDG_RUNTIME_DIR/tern-<container>/daemon.sock` | The container's session daemon socket. |
| `journalctl --user -u tern-<container>` | Service log; the relay endpoint id is read from here. |

## Troubleshooting

### Panes see the host's `$HOME` or the host's sessions

The service is talking to the host's daemon. Check the unit:

```console
$ grep '^ExecStart=' ~/.config/systemd/user/tern-trixie.service
```

`ExecStart` must contain `TERN_DAEMON_SOCKET` pointing at
`$XDG_RUNTIME_DIR/tern-trixie/daemon.sock`. If it is missing, the unit was written by an
older version; re-run `./tern-distrobox install trixie`.

`omp` sessions follow the same split: a Tern window attached to the host host lists the
host's session store; a window attached to the container host lists the container's store.

If `status` prints a `config` line, the unit on disk differs from the registry (for example
after an older install or a manual edit); re-run `install`.

### `host home is unknown`

```text
inside a distrobox container but the host home is unknown; set DISTROBOX_HOST_HOME
```

The command runs inside a container, `DISTROBOX_HOST_HOME` is unset, and neither the host
passwd file distrobox mounts (`/run/host/etc/passwd`) nor
`distrobox-host-exec sh -c 'printf %s "$HOME"'` yielded a home (the probe has a 10 s
timeout). Host-side state (units, registry, hosts, keys) is deliberately not written into
the container home. Run the command from a `distrobox enter` shell, or set
`DISTROBOX_HOST_HOME` to the host home.

### `install` refuses to manage another unit

```text
unit tern-trixie.service resolves to "...", not "..."; refusing to manage another unit
```

Systemd loaded a unit from a different path than the one this install wrote. This is what
happens after an older version wrote the unit into the container home: the host service
keeps running from the old path while the install writes a new file. Remove the stray unit
(inside the container: `~/.config/systemd/user/tern-<container>.service`), make sure the
host home is right, then re-run `install`. The tool never takes over a unit it did not
write.

### `status` says `daemon idle`

Expected when no Tern window is attached: the service is up, and the daemon starts on the
first connection and exits when idle. Attach a Tern window and run `status` again.

### Port already in use

`install` refuses an explicit `--port` that is bound (unless it is this install's own
running port). Pick another port, or bind a specific address with
`--listen 192.168.1.10 --port 8377`. The default `[::]` means every interface.

### The Tern app is refused, but `doctor` passes

The app logs in with the Tern key Tern paired with this machine (`tern-paired`), while
`install`'s own doctor uses `~/.ssh/id_ed25519`. If the container's log says

```text
denied over relay: no offered key may log in; ... key ssh-ed25519 SHA256:...: not in
<container $HOME>/.config/tern/authorized_keys
```

then the app's key is not authorized. A current `install` adds the host's Tern device keys
automatically; for a container installed by an older build, run
`./tern-distrobox authorize-devices <container>` and retry the connection. `status` reports
`devices N of M Tern device key(s) authorized`.

### A phone cannot reach the container

If the phone paired after install, run `authorize-devices <container>`; a fresh `install`
already authorized the Tern-paired keys present at that time. Then add the host's relay
address (`<user>@<endpoint-id>`, shown by `status`) on the phone. The phone connects through
the relay, not the LAN address, unless it is on the same network.

### The window keeps reconnecting

Check `journalctl --user -u tern-<container> -n 100`. A `remote client attached` line means
a window is retrying; the most common cause is a unit restart that killed the existing
daemon (restarts are a fresh daemon, so panes from the old one are gone). Reconnecting the
window attaches to the new daemon.

## Development

```console
$ go vet ./...
$ go test ./...
```

`main_test.go` covers the unit template rendering, hosts-file editing and name-based
reconciliation, key merging, host path/config resolution, listen address parsing, and
flag/name parsing. The project has no dependencies beyond the Go standard library.

## Docs

- [`docs/cli.md`](docs/cli.md) - command reference, state layout, error behavior
- [`docs/service-runtime.md`](docs/service-runtime.md) - unit anatomy, daemon socket, relay
  and hosts semantics, failure modes
