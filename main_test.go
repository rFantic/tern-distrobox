package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const testTern = "/home/nghianh/.local/bin/tern"

func TestServeStopPattern(t *testing.T) {
	state := "/home/nghianh/distrobox/trixie/.config/tern"
	pattern := serveStopPattern(testTern, state)
	cases := []struct {
		name, cmdline string
		want          bool
	}{
		{"current listen", testTern + " remote serve --user --listen [::]:8377 --state-dir " + state + " --authorized-keys /x", true},
		{"old listen", testTern + " remote serve --user --listen 192.168.68.182:8377 --state-dir " + state + " --authorized-keys /x", true},
		{"host serve", testTern + " remote serve --user --state-dir /home/nghianh/.config/tern ", false},
		{"state dir prefix", testTern + " remote serve --user --state-dir " + state + "-other --authorized-keys /x", false},
		{"no state dir", testTern + " remote serve --user --listen [::]:8377", false},
		{"daemon", testTern + " daemon --socket /run/user/1000/tern-trixie/daemon.sock", false},
		{"wrapper", "/bin/sh /usr/bin/distrobox enter -T -n trixie -- pkill -TERM -f \"" + pattern + "\"", false},
	}
	for _, c := range cases {
		got, err := regexp.MatchString(pattern, c.cmdline)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got != c.want {
			t.Errorf("%s: pattern %q matches %q = %v, want %v", c.name, pattern, c.cmdline, got, c.want)
		}
	}
	// The pattern is a POSIX ERE, so Go's regexp reads it the same way pkill does.
	if !strings.HasPrefix(pattern, `^/home/nghianh/\.local/bin/tern remote serve `) {
		t.Errorf("pattern is not anchored at tern: %q", pattern)
	}
}

func TestListenAddress(t *testing.T) {
	for _, c := range []struct {
		listen string
		port   int
		want   string
	}{
		{"[::]", 8377, "[::]:8377"},
		{"::", 8377, "[::]:8377"},
		{"", 8377, "[::]:8377"},
		{"0.0.0.0", 8377, "0.0.0.0:8377"},
		{"192.168.68.182", 8377, "192.168.68.182:8377"},
	} {
		if got := listenAddress(c.listen, c.port); got != c.want {
			t.Errorf("listenAddress(%q, %d) = %q, want %q", c.listen, c.port, got, c.want)
		}
	}
}

func testUnitData() unitData {
	return unitData{
		Container: "trixie", Address: "[::]:8377", Home: "/home/nghianh/distrobox/trixie",
		Tern: testTern, StateDir: "/home/nghianh/distrobox/trixie/.config/tern",
		Authorized:   "/home/nghianh/distrobox/trixie/.config/tern/authorized_keys",
		DaemonSocket: "/run/user/1000/tern-trixie/daemon.sock",
		StopPattern:  serveStopPattern(testTern, "/home/nghianh/distrobox/trixie/.config/tern"),
	}
}

func TestRenderServeUnit(t *testing.T) {
	unit, err := renderUnit(serveUnitTemplate, testUnitData())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Description=Tern remote service for the distrobox \"trixie\" ([::]:8377)",
		"StartLimitIntervalSec=0",
		"distrobox enter -T -n trixie -- /usr/bin/env TERN_DAEMON_SOCKET=/run/user/1000/tern-trixie/daemon.sock /home/nghianh/.local/bin/tern remote serve --user --listen [::]:8377 --state-dir /home/nghianh/distrobox/trixie/.config/tern --authorized-keys /home/nghianh/distrobox/trixie/.config/tern/authorized_keys",
		`ExecStop=-/usr/bin/distrobox enter -T -n trixie -- pkill -TERM -f "^/home/nghianh/\\.local/bin/tern remote serve .*--state-dir /home/nghianh/distrobox/trixie/\\.config/tern "`,
		"Restart=always",
		"WantedBy=default.target",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("serve unit lacks %q:\n%s", want, unit)
		}
	}
	if strings.Contains(unit, "%t") {
		t.Error("unit contains a percent-t systemd specifier; paths must be literal")
	}
}

func TestUnitMatchesConfig(t *testing.T) {
	unit, err := renderUnit(serveUnitTemplate, testUnitData())
	if err != nil {
		t.Fatal(err)
	}
	c := &config{Port: 8377, Listen: "[::]", SocketDir: "/run/user/1000/tern-trixie"}
	if !unitMatchesConfig(unit, c) {
		t.Error("rendered unit does not match its own config")
	}
	other := *c
	other.Port = 8378
	if unitMatchesConfig(unit, &other) {
		t.Error("unit matched a different port")
	}
	noSocket := strings.Replace(unit, "TERN_DAEMON_SOCKET=", "TERN_OTHER_SOCKET=", 1)
	if unitMatchesConfig(noSocket, c) {
		t.Error("unit without the per-container daemon socket matched")
	}
}

func TestDialAddress(t *testing.T) {
	c := &config{User: "nghianh", Port: 8377}
	if got := c.address(); got != "nghianh@127.0.0.1:8377" {
		t.Errorf("address = %q", got)
	}
	if got := c.dialAddress(); got != "nghianh@127.0.0.1:8377" {
		t.Errorf("dialAddress without endpoint = %q", got)
	}
	c.Endpoint = "70d21a3e71ed5a7ad32f3d99f7df6950b3630e1ff22f4ac7ae74a5e38fd5d025"
	if got := c.relayAddress(); got != "nghianh@"+c.Endpoint {
		t.Errorf("relayAddress = %q", got)
	}
	if got := c.dialAddress(); got != "nghianh@"+c.Endpoint {
		t.Errorf("dialAddress with endpoint = %q", got)
	}
}

func TestHosts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TERN_CONFIG_DIR", filepath.Join(home, "tern"))
	path := filepath.Join(hostTernConfigDir(), "hosts")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	initial := "nghianh@ompdev\tnghianh@ompdev\n# not an entry\nsomehost\n"
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	address := "nghianh@127.0.0.1:8377"
	for i := 0; i < 2; i++ {
		changed, err := upsertHost(path, address, "trixie")
		if err != nil {
			t.Fatal(err)
		}
		if changed != (i == 0) {
			t.Errorf("upsert #%d changed = %v, want %v", i+1, changed, i == 0)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(b), address); got != 1 {
		t.Errorf("hosts has %d entries for %s, want 1:\n%s", got, address, b)
	}
	if !strings.HasSuffix(string(b), "\n") || strings.HasSuffix(string(b), "\n\n") {
		t.Errorf("hosts file does not end with exactly one newline: %q", b)
	}
	if !strings.Contains(string(b), "nghianh@ompdev\tnghianh@ompdev\n") {
		t.Errorf("upsert dropped an unrelated entry:\n%s", b)
	}
	removed, err := removeHost(path, address)
	if err != nil || !removed {
		t.Fatalf("removeHost = %v, %v", removed, err)
	}
	b, _ = os.ReadFile(path)
	if strings.Contains(string(b), address) {
		t.Errorf("removeHost left the entry:\n%s", b)
	}
	if removed, err := removeHost(path, address); err != nil || removed {
		t.Errorf("second removeHost = %v, %v; want false, nil", removed, err)
	}
	// A file without a final newline is rewritten once, even when the entry matches.
	if err := os.WriteFile(path, []byte(address+"\ttrixie"), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, err := upsertHost(path, address, "trixie"); err != nil || !changed {
		t.Fatalf("upsert without trailing newline = %v, %v; want true, nil", changed, err)
	}
	b, _ = os.ReadFile(path)
	if !strings.HasSuffix(string(b), "\n") {
		t.Errorf("upsert did not normalize the trailing newline: %q", b)
	}
}

func TestHostsReconcile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TERN_CONFIG_DIR", filepath.Join(home, "tern"))
	path := filepath.Join(hostTernConfigDir(), "hosts")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	initial := "nghianh@oldendpoint\ttrixie\nnear@nobara-pc\nnghianh@secondendpoint\ttrixie\n"
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	removed, err := removeStaleHosts(path, "trixie", "nghianh@newendpoint")
	if err != nil || !removed {
		t.Fatalf("removeStaleHosts = %v, %v; want true, nil", removed, err)
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "trixie") {
		t.Errorf("stale trixie entries left:\n%s", b)
	}
	if !strings.Contains(string(b), "near@nobara-pc") {
		t.Errorf("unrelated entry dropped:\n%s", b)
	}
	if changed, err := upsertHost(path, "nghianh@newendpoint", "trixie"); err != nil || !changed {
		t.Fatalf("upsert = %v, %v", changed, err)
	}
	if removed, err := removeStaleHosts(path, "trixie", "nghianh@newendpoint"); err != nil || removed {
		t.Errorf("removeStaleHosts removed the current entry: %v, %v", removed, err)
	}
	if removed, err := removeHostsNamed(path, "trixie"); err != nil || !removed {
		t.Errorf("removeHostsNamed = %v, %v; want true, nil", removed, err)
	}
	b, _ = os.ReadFile(path)
	if strings.Contains(string(b), "trixie") {
		t.Errorf("removeHostsNamed left the entry:\n%s", b)
	}
	if !strings.Contains(string(b), "near@nobara-pc") {
		t.Errorf("removeHostsNamed dropped an unrelated entry:\n%s", b)
	}
}

func TestFreePort(t *testing.T) {
	p, err := freePort("127.0.0.1", 9100)
	if err != nil {
		t.Fatal(err)
	}
	if p < 9100 || p >= 9300 {
		t.Errorf("freePort(9100) = %d, out of range", p)
	}
	if udpTakenAt("127.0.0.1", p) {
		t.Errorf("freePort returned a taken port %d", p)
	}
}

const testHostKeys = `ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAAAnearKeyBody near@nobara-pc
ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAAAternPaired tern-paired 2026-11-19
ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAAAherdrKeyBody herdr-mobile
# comment
`

func TestParseKeyLine(t *testing.T) {
	k, ok := parseKeyLine("ssh-ed25519 AAAABODY tern-paired 2026-11-19")
	if !ok || k.typ != "ssh-ed25519" || k.body != "AAAABODY" || k.comment != "tern-paired 2026-11-19" {
		t.Errorf("parseKeyLine = %+v, %v", k, ok)
	}
	if !isTernDeviceKey(k) {
		t.Error("tern-paired is not seen as a Tern device key")
	}
	for _, line := range []string{"", "# ssh-ed25519 AAAABODY x", "not-a-key AAAABODY", "ssh-ed25519"} {
		if _, ok := parseKeyLine(line); ok {
			t.Errorf("parseKeyLine(%q) accepted a non-key", line)
		}
	}
	if isTernDeviceKey(authorizedKey{comment: "near@nobara-pc"}) {
		t.Error("a laptop key is seen as a Tern device key")
	}
	if !isTernDeviceKey(authorizedKey{comment: "tern@localhost"}) || !isTernDeviceKey(authorizedKey{comment: "tern"}) {
		t.Error("Tern device key comments not recognized")
	}
}

func TestAddDeviceKeys(t *testing.T) {
	existing := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAAAternPaired tern-paired 2026-11-19\n"
	if added := addDeviceKeys(existing, []string{testHostKeys}, true); len(added) != 0 {
		t.Errorf("already-authorized key added again: %v", added)
	}
	added := addDeviceKeys("", []string{testHostKeys}, true)
	if len(added) != 1 || !strings.Contains(added[0], "tern-paired") {
		t.Errorf("ternOnly added %v; want just tern-paired", added)
	}
	all := addDeviceKeys("", []string{testHostKeys}, false)
	if len(all) != 3 {
		t.Errorf("explicit file added %d keys, want 3: %v", len(all), all)
	}
}

func TestHostTernDeviceKeys(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DISTROBOX_HOST_HOME", home)
	if keys := hostTernDeviceKeys(); len(keys) != 0 {
		t.Fatalf("without authorized_keys: %v", keys)
	}
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := "ssh-ed25519 AAAAnear near@nobara-pc\n" +
		"ssh-ed25519 AAAApaired tern-paired 2026-11-19\n" +
		"ssh-ed25519 AAAAphone tern@nghianh\n" +
		"ssh-ed25519 AAAApaired tern-paired 2026-11-19\n" +
		"ssh-ed25519 AAAAherdr herdr-mobile\n"
	if err := os.WriteFile(filepath.Join(home, ".ssh", "authorized_keys"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	keys := hostTernDeviceKeys()
	if len(keys) != 2 {
		t.Fatalf("hostTernDeviceKeys = %v; want the paired and tern@ keys once each", keys)
	}
	if !strings.Contains(keys[0], "tern-paired") || !strings.Contains(keys[1], "tern@") {
		t.Errorf("hostTernDeviceKeys = %v", keys)
	}
}

func TestEndpointPattern(t *testing.T) {
	id := "70d21a3e71ed5a7ad32f3d99f7df6950b3630e1ff22f4ac7ae74a5e38fd5d025"
	for _, line := range []string{
		`{"listening":"[::]:8377","fingerprint":"SHA256:x","endpoint_id":"` + id + `","relay":"https://my.omp.sh/"}`,
		"tern remote serve: listening on [::]:8377, host key SHA256:x, endpoint id " + id + " (relay https://my.omp.sh/)",
	} {
		m := endpointPattern.FindStringSubmatch(line)
		if m == nil || (m[1] != id && m[2] != id) {
			t.Errorf("endpointPattern missed %q", line)
		}
	}
	if m := endpointPattern.FindStringSubmatch("no endpoint here"); m != nil {
		t.Errorf("endpointPattern matched junk: %v", m)
	}
}

func TestParseFlagsAndName(t *testing.T) {
	fs, o := newInstallFlags()
	name, err := parseFlagsAndName(fs, []string{"trixie", "--port", "8377"})
	if err != nil || name != "trixie" || *o.port != 8377 {
		t.Errorf("name, err, port = %q, %v, %d", name, err, *o.port)
	}
	if *o.listen != "[::]" {
		t.Errorf("default --listen = %q, want [::]", *o.listen)
	}
	fs, o = newInstallFlags()
	if _, err := parseFlagsAndName(fs, []string{"--tern", "/x/tern", "trixie", "--no-start", "--listen", "0.0.0.0"}); err != nil || !*o.noStart || *o.ternPath != "/x/tern" || *o.listen != "0.0.0.0" {
		t.Errorf("flags before/after name: %v, noStart=%v, tern=%q, listen=%q", err, *o.noStart, *o.ternPath, *o.listen)
	}
	fs, _ = newInstallFlags()
	if _, err := parseFlagsAndName(fs, []string{"--port"}); err == nil {
		t.Error("expected an error for a flag without a value")
	}
	fs, _ = newInstallFlags()
	if _, err := parseFlagsAndName(fs, []string{"a", "b"}); err == nil {
		t.Error("expected an error for two names")
	}
	fs, _ = newInstallFlags()
	if _, err := parseFlagsAndName(fs, []string{"--bogus", "trixie"}); err == nil {
		t.Error("expected an error for an unknown flag")
	}
}

func TestValidateName(t *testing.T) {
	for _, ok := range []string{"trixie", "mvision-worker-1", "a_b"} {
		if err := validateName(ok); err != nil {
			t.Errorf("validateName(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "-x", "a/b", "a b", ".hidden"} {
		if err := validateName(bad); err == nil {
			t.Errorf("validateName(%q) = nil", bad)
		}
	}
}

func TestPubFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DISTROBOX_HOST_HOME", home)
	if _, err := pubFile(""); err == nil {
		t.Error("expected an error with no public key")
	}
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(home, ".ssh", "id_ed25519.pub")
	if err := os.WriteFile(key, []byte("ssh-ed25519 AAAA test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := pubFile("")
	if err != nil || got != key {
		t.Errorf("pubFile() = %q, %v; want %q", got, err, key)
	}
	if got, err := pubFile("/some/other.pub"); err != nil || got != "/some/other.pub" {
		t.Errorf("override: pubFile() = %q, %v", got, err)
	}
}

func TestHostHomeFromHostPasswd(t *testing.T) {
	oldIn, oldPath := inDistrobox, hostPasswdPath
	inDistrobox = func() bool { return true }
	hostPasswdPath = filepath.Join(t.TempDir(), "passwd")
	t.Cleanup(func() {
		inDistrobox, hostPasswdPath = oldIn, oldPath
	})
	t.Setenv("DISTROBOX_HOST_HOME", "")
	line := fmt.Sprintf("near:x:%d:1001:near:/home/near:/bin/bash\n", os.Getuid())
	if err := os.WriteFile(hostPasswdPath, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := hostHome(); got != "/home/near" {
		t.Errorf("hostHome without DISTROBOX_HOST_HOME = %q, want /home/near", got)
	}
}

func TestHostTernConfigDir(t *testing.T) {
	old := inDistrobox
	inDistrobox = func() bool { return false }
	t.Cleanup(func() { inDistrobox = old })
	t.Setenv("TERN_CONFIG_DIR", "/custom/tern")
	if got := hostTernConfigDir(); got != "/custom/tern" {
		t.Errorf("TERN_CONFIG_DIR: %q", got)
	}
	home := t.TempDir()
	t.Setenv("TERN_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("DISTROBOX_HOST_HOME", home)
	if got := hostTernConfigDir(); got != filepath.Join(home, ".config", "tern") {
		t.Errorf("distrobox host: %q", got)
	}
	t.Setenv("DISTROBOX_HOST_HOME", "")
	if got := hostTernConfigDir(); got != filepath.Join(home, "xdg", "tern") {
		t.Errorf("xdg: %q", got)
	}
}

func TestHostTernConfigDirInDistrobox(t *testing.T) {
	old := inDistrobox
	inDistrobox = func() bool { return true }
	t.Cleanup(func() { inDistrobox = old })
	home := t.TempDir()
	t.Setenv("TERN_CONFIG_DIR", "")
	t.Setenv("DISTROBOX_HOST_HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "/container/xdg")
	if got := hostTernConfigDir(); got != filepath.Join(home, ".config", "tern") {
		t.Errorf("distrobox host config: %q", got)
	}
}

func TestRegistryRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DISTROBOX_HOST_HOME", home)
	c := &config{
		Container: "trixie", User: "nghianh", Home: "/home/nghianh/distrobox/trixie",
		StateDir: "/s", Authorized: "/s/authorized_keys", Tern: testTern, Port: 8377,
		Listen: "[::]", SocketDir: "/run/user/1000/tern-trixie",
		Endpoint: "70d21a3e71ed5a7ad32f3d99f7df6950b3630e1ff22f4ac7ae74a5e38fd5d025",
		Unit:     "/u/tern-trixie.service", HostTern: testTern,
	}
	if err := saveConfig(c); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(registryPath("trixie"))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["socketDir"] != c.SocketDir || raw["unit"] != c.Unit || raw["listen"] != c.Listen || raw["endpoint"] != c.Endpoint {
		t.Errorf("registry lost fields: %v", raw)
	}
	got, err := loadConfig("trixie")
	if err != nil {
		t.Fatal(err)
	}
	if *got != *c {
		t.Errorf("round trip: %+v != %+v", got, c)
	}
	if _, err := loadConfig("missing"); err == nil {
		t.Error("expected an error for an unknown container")
	}
}

func TestSplitListen(t *testing.T) {
	for _, tc := range []struct {
		in   string
		host string
		port int
	}{
		{"", "[::]", 0},
		{"[::]", "[::]", 0},
		{"192.168.68.182", "192.168.68.182", 0},
		{"192.168.68.182:8377", "192.168.68.182", 8377},
		{"[::1]:9000", "::1", 9000},
	} {
		host, port := splitListen(tc.in)
		if host != tc.host || port != tc.port {
			t.Errorf("splitListen(%q) = %q, %d; want %q, %d", tc.in, host, port, tc.host, tc.port)
		}
	}
}
