package sshconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	gwKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGatewayKeyGatewayKeyGatewayKeyGatewayKey00"
	vmKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDevVMKeyDevVMKeyDevVMKeyDevVMKeyDevVMKey00"
)

func read(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestWriteJettyConfigPinsKnownHosts(t *testing.T) {
	dir := t.TempDir()
	userCfg := "Host work\n  User me\n"
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte(userCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	known := []KnownHost{
		{Names: []string{"jetty-gw", "10.201.0.2"}, Key: gwKey},
		{Names: []string{"dev", "10.202.0.11"}, Key: vmKey},
	}
	frag := "Host dev\n  HostName 10.201.0.2\n  Port 2211\n"
	if _, err := WriteJettyConfig(frag, known, dir); err != nil {
		t.Fatal(err)
	}

	khPath := filepath.Join(dir, KnownHostsFile)
	kh := read(t, khPath)
	for _, want := range []string{"jetty-gw,10.201.0.2 " + gwKey + "\n", "dev,10.202.0.11 " + vmKey + "\n"} {
		if !strings.Contains(kh, want) {
			t.Errorf("known_hosts missing %q:\n%s", want, kh)
		}
	}
	if st, _ := os.Stat(khPath); st.Mode().Perm() != 0o600 {
		t.Errorf("known_hosts mode = %v", st.Mode().Perm())
	}

	cfg := read(t, filepath.Join(dir, ConfigFile))
	wantBlock := "Host jetty-gw 10.201.0.2 dev 10.202.0.11\n" +
		"  UserKnownHostsFile ~/.ssh/known_hosts ~/.ssh/known_hosts2 \"" + khPath + "\"\n"
	if !strings.HasPrefix(cfg, wantBlock) {
		t.Errorf("jetty_config should start with known-hosts block:\n%s", cfg)
	}
	if !strings.HasSuffix(cfg, frag) {
		t.Errorf("jetty_config lost the fragment:\n%s", cfg)
	}

	main := read(t, filepath.Join(dir, "config"))
	if main != "Include jetty_config\n\n"+userCfg {
		t.Errorf("unexpected ~/.ssh/config:\n%s", main)
	}

	// Rewriting with a VM removed drops its key and pattern and does not re-add the Include.
	if _, err := WriteJettyConfig(frag, known[:1], dir); err != nil {
		t.Fatal(err)
	}
	if kh := read(t, khPath); strings.Contains(kh, vmKey) {
		t.Errorf("deleted VM key still pinned:\n%s", kh)
	}
	if cfg := read(t, filepath.Join(dir, ConfigFile)); !strings.HasPrefix(cfg, "Host jetty-gw 10.201.0.2\n") {
		t.Errorf("stale patterns in jetty_config:\n%s", cfg)
	}
	if main := read(t, filepath.Join(dir, "config")); strings.Count(main, "Include jetty_config") != 1 {
		t.Errorf("Include duplicated:\n%s", main)
	}
}

func TestWriteJettyConfigSkipsMalformedAndEmpty(t *testing.T) {
	dir := t.TempDir()
	known := []KnownHost{
		{Names: []string{"evil\n  ProxyCommand x"}, Key: vmKey},
		{Names: []string{"*"}, Key: vmKey},
		{Names: []string{"dev"}, Key: "ssh-ed25519 AAAA\nHost *"},
	}
	if _, err := WriteJettyConfig("Host jetty-gw\n", known, dir); err != nil {
		t.Fatal(err)
	}
	if cfg := read(t, filepath.Join(dir, ConfigFile)); cfg != "Host jetty-gw\n" {
		t.Errorf("malformed entries leaked into jetty_config:\n%s", cfg)
	}
	kh := read(t, filepath.Join(dir, KnownHostsFile))
	for _, line := range strings.Split(strings.TrimSpace(kh), "\n") {
		if !strings.HasPrefix(line, "#") {
			t.Errorf("unexpected known_hosts line %q", line)
		}
	}
}
