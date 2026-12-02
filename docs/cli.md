---
id: cli
title: CLI reference and install pipeline
tags: [cli, install, systemd, distrobox, tern]
scope: cli
source_files:
  - main.go
analyzed_commit: 6d29ec044e5f05f819d6bb33cf833bbb3d60de5b
analyzed_at: 2026-12-02T07:57:44Z
status: current
---

# CLI reference and install pipeline

`tern-distrobox` is a single-file Go program (standard library only). It installs, inspects
and removes one systemd user service per distrobox container. The service is what exposes
the container to Tern; see [service-runtime](service-runtime.md) for the runtime model.

## Invocation model

The CLI works both on the host and inside the container. All *host* commands (`systemctl`,
`journalctl`, `distrobox`, host `tern`) go through `hostCmd`, which wraps them in
`distrobox-host-exec` when `/run/.containerenv` exists. Host paths are resolved with
`hostHome()` (honors `DISTROBOX_HOST_HOME`) and `hostTernConfigDir()`.

Container commands are wrapped as `distrobox enter -T -n <container> -- <cmd>` (`-T`
disables a TTY; stdin/stdout are piped). Commands that must read a pipe use `sh -c` with
positional arguments, e.g. `sh -c 'umask 077; cat > "$1"' sh <path>`.

Container names must match `^[A-Za-z0-9][A-Za-z0-9_.-]*$`.

Flags and the single positional container name may be interleaved, unlike Go's `flag`
package default (which stops at the first positional). The parser separates flag tokens and
names, gives non-boolean flags their following token, and then calls `fs.Parse(flagArgs)`.
`--` ends parsing.

Exit codes: `0` success; `1` any command error; `2` usage error (no command, unknown
command, bad flags, wrong number of names). Errors print as `tern-distrobox: <error>`.

## Commands

### `install <container> [flags]`

| Flag | Type | Default | Notes |
|---|---|---|---|
| `--port` | int | `0` (auto) | UDP port. `0` means previous port or first free from 8377. |
| `--listen` | string | `[::]` | Listen address. `host:port` accepted; its port fills `--port` when `--port` is `0`. |
| `--user` | string | container `id -un` | Address/relay user. |
| `--key` | path | none | Client public key. Default: first existing of `~/.ssh/id_ed25519.pub`, `id_ecdsa.pub`, `id_rsa.pub` (in the host home). |
| `--tern` | path | none | Tern binary inside the container; validated executable with `test -x`. |
| `--no-start` | bool | `false` | Write unit + hosts entry, skip start, endpoint read, trust and doctor. |

Pipeline:

1. **Detect container facts.** `id -un`, `printenv HOME`, `printenv XDG_CONFIG_HOME`.
   `StateDir = ${XDG_CONFIG_HOME:-$HOME/.config}/tern`,
   `Authorized = StateDir/authorized_keys`, `SocketDir = $XDG_RUNTIME_DIR/tern-<container>`.
2. **Resolve Tern.** Host Tern: `--tern` override, else `lookTern` (host `PATH`, or the
   executable's own dir / `~/.local/bin`). Container Tern: `--tern`, else the host Tern if
   `test -x` succeeds inside the container, else `command -v tern` inside it.
3. **Choose the port.** With `--port`: accept if the port cannot be bound at `--listen`
   (free), or it equals the previous install's port while that install's unit is active.
   Without `--port`: reuse the previous port when the unit is active or the port is free;
   otherwise `freePort` scans 8377..8576 and returns the first UDP port that binds.
4. **Container state.** `mkdir -p -m 700 StateDir`; append the client key and every Tern
   device key from the host's `~/.ssh/authorized_keys` (comments `tern`, `tern-*`, `tern@`,
   `tern `) to `Authorized` (mode 0600, add-only by key body). The app logs in with its
   paired key, so authorizing only `id_*.pub` lets doctor pass but refuses a Tern window.
   Host key: `tern remote host-key --state-dir StateDir`, JSON `{"fingerprint": ...}`;
   required.
5. **Unit.** Render `serveUnitTemplate` with container, listen address, container home,
   Tern path, state dir, authorized keys path, daemon socket and an `ExecStop` pattern
   (`^` + regexp-escaped `tern remote serve --user --listen <address>`, with backslashes
   doubled for systemd's unit-file parser). Write
   `~/.config/systemd/user/tern-<container>.service`, `systemctl --user daemon-reload`,
   `enable`, then `restart` unless `--no-start`.
6. **Hosts entry.** Unless `--no-start`, read the relay endpoint id from the service
   journal (`journalctl --user -u tern-<container> -n 400`, last match of
   `endpoint id <64 hex>` or `"endpoint_id":"<64 hex>"`, 10 tries x 500 ms). Entry address
   is `user@endpoint` when known, else `user@127.0.0.1:port`. When the endpoint is known,
   remove the loopback entry for the same container. Upsert `<address>\t<container>` into
   `hostTernConfigDir()/hosts`.
7. **Persist + verify.** Write the registry (mode 0600), `tern remote trust <address>
   <fingerprint>`, then `tern remote doctor <address>` (45 s per attempt, 3 min total, so a
   hung doctor fails install instead of blocking it). A doctor failure fails `install`.

`install` is idempotent. Existing authorized keys are preserved; the unit is regenerated;
the hosts entry is replaced in place; the registry is overwritten. Changing `--port`,
`--listen`, `--user` or `--tern` and re-running install is the supported way to change the
service.

### `status <container>`

Requires a registry entry; otherwise:

```
not installed (no registry entry for "<name>"); run: tern-distrobox install <name>
```

Prints:

- `container` - name, user, home
- `address` - `user@127.0.0.1:port`
- `relay` - `user@endpoint (through https://my.omp.sh/)` when the endpoint is known; if the
  registry lacks it, `status` re-reads the journal and (on success) does not persist it
- `unit` - `systemctl --user is-active tern-<container>.service`
- `listen` - UDP address plus whether it binds right now (`udpTakenAt`)
- `host key` - `tern remote host-key` fingerprint from container state
- `devices` - how many of the host's Tern device keys are in the container's
  `authorized_keys`, plus an `authorize-devices` hint when some are missing
- `daemon` - `idle (no socket; the service starts it when a window connects)` when the
  container has no daemon socket, else the socket path followed by `tern ls` sessions run
  with `TERN_DAEMON_SOCKET=<socket>`
- `doctor` - output of `tern remote doctor <dialAddress>` (bounded at 45 s)

Exits non-zero when doctor fails.

### `authorize-devices <container> [--key FILE]`

Copies public keys into the container's `authorized_keys`, adding only bodies not already
present. `install` already does this for the device keys paired at install time; run this
after pairing a new device (a phone, another computer) so it may log in.

- Default: read `~/.ssh/authorized_keys` on the host and keep only Tern device keys. Those
  are keys whose comment is `tern`, starts with `tern-`/`tern@`/`tern ` (Tern writes
  `tern-paired` when it pairs a device, and typically `tern` for local devices).
- `--key FILE`: copy every parseable key from `FILE` (no Tern filtering). The `--key` flag
  also serves as the source override, not the output.
- Parsable key types: `ssh-ed25519`, `ssh-rsa`, `ssh-dss`, `ecdsa-sha2-nistp256/384/521`,
  `sk-ssh-ed25519@openssh.com`, `sk-ecdsa-sha2-nistp256@openssh.com`.
- Duplicate detection is by key body, so comments may differ.
- Writes the merged file with `umask 077; cat > ...` via a temp pipe; mode 0600.

Reports `devices    added N key(s) to <path> from <source>` and one line per key
(`type comment`), or `<path> already has every key from <source>`.

A phone reaches the container as a host either at `<user>@<LAN ip>:<port>` or through the
relay as `<user>@<endpoint-id>`. The relay path still needs the phone's public key in the
container's `authorized_keys`; that is what this command copies.

### `uninstall <container> [--purge]`

1. `systemctl --user disable --now` and delete both `tern-<container>.service` and the
   legacy `tern-<container>-daemon.service` (the legacy name may exist from older installs).
2. `systemctl --user daemon-reload`.
3. Remove both possible hosts entries: `dialAddress` (relay if known, else loopback) and the
   loopback address.
4. Delete the registry entry.
5. `--purge`: `rm -rf -- "$StateDir"` inside the container, after refusing any path that
   does not end in `/tern` (and is not exactly `/tern`). This deletes the host key and
   authorized keys; it does not delete the daemon's sessions.

Prints `removed    tern-<container>.service, hosts entry <address> (hosts changed: <bool>)`.
Uninstalling an entry whose service is already gone still removes files and the hosts line;
systemctl errors are reported to stderr but do not abort the rest of the removal.

## Registry

`~/.config/tern-distrobox/<container>.json`, mode 0600, directory mode 0700, JSON with:

| Field | Meaning |
|---|---|
| `container` | container name |
| `user` | login user reported by `id -un` (or `--user`) |
| `home` | container `$HOME` |
| `stateDir` | container Tern state dir (host key, `authorized_keys`) |
| `authorizedKeys` | `stateDir/authorized_keys` |
| `tern` | Tern executable the service runs inside the container |
| `port` | chosen UDP port |
| `listen` | listen host (`[::]`, an IP, a hostname) |
| `socketDir` | `$XDG_RUNTIME_DIR/tern-<container>` |
| `endpoint` | last relay endpoint id read from the journal (may be empty) |
| `unit` | absolute unit path |
| `hostTern` | host Tern executable used for doctor/trust |

`status`, `authorize-devices` and `uninstall` read this file; none of them work without it.

## Environment

- `TERN_CONFIG_DIR` - host Tern config dir, default `~/.config/tern`, used for the hosts
  file and passed to host `tern` calls. When set, it wins over everything else.
- `DISTROBOX_HOST_HOME` - set by distrobox inside the container; makes all host-path
  resolution use the host home rather than the container home.
- `XDG_CONFIG_HOME` - used for Tern config dir on the host (when not inside distrobox) and
  for the container's state root.
- `XDG_RUNTIME_DIR` - root of the per-container daemon socket dir.

## Error behavior worth knowing

- Missing container: `id -un` inside fails; message names the container and asks whether it
  is a distrobox container.
- No Tern: `no tern inside "<container>": <path> is not executable there and `tern` is not
  on the container PATH; pass --tern`.
- Port busy: `UDP <address> is in use; pass another --port`.
- Port scan exhausted: `no free UDP port in 8377..8576`.
- Host key output missing fingerprint: `tern remote host-key: unexpected output "<out>"`.
- Trust or doctor failure: the command returns the underlying output; the unit and hosts
  entry remain installed, so `status` can be used to diagnose and `install` re-run.
- `uninstall --purge` guard: `refusing to delete "<stateDir>"`.
