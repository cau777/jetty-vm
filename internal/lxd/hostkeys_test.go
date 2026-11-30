package lxd

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cau777/jetty-vm/internal/db"
	"github.com/cau777/jetty-vm/internal/sshconfig"
)

// fakeClient serves instance lookups and `cat` of the host key from in-memory guests.
type fakeClient struct {
	status  map[string]string // instance -> status
	hostKey map[string]string // instance -> .pub contents
	execs   []string
}

func (f *fakeClient) Request(_ context.Context, method, p string, _ any, _ *string, _ bool) (any, error) {
	if method == http.MethodGet && p == "/1.0/instances?recursion=1" {
		var out []any
		for name, st := range f.status {
			if name == GatewayName {
				continue
			}
			out = append(out, map[string]any{"name": name, "status": st})
		}
		return out, nil
	}
	if method == http.MethodGet && strings.HasPrefix(p, "/1.0/instances/") {
		name := strings.TrimPrefix(p, "/1.0/instances/")
		if st, ok := f.status[name]; ok {
			return map[string]any{"name": name, "status": st}, nil
		}
		return nil, &Error{Message: "not found", NotFound: true}
	}
	return nil, &Error{Message: "unexpected request " + method + " " + p}
}
func (f *fakeClient) GetFile(context.Context, string, string) ([]byte, error) { return nil, nil }
func (f *fakeClient) PutFile(context.Context, string, string, []byte, int, int, int) error {
	return nil
}
func (f *fakeClient) DeleteFile(context.Context, string, string) error { return nil }
func (f *fakeClient) Execute(_ context.Context, instance string, cmd []string, _ ExecOpts) (ExecResult, error) {
	f.execs = append(f.execs, instance+":"+strings.Join(cmd, " "))
	key, ok := f.hostKey[instance]
	if !ok {
		return ExecResult{ExitCode: 1, Stderr: []byte("no such file")}, nil
	}
	return ExecResult{Stdout: []byte(key + " root@" + instance + "\n")}, nil
}

const (
	testGWKey  = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGatewayKeyGatewayKeyGatewayKeyGatewayKey00"
	testDevKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDevVMKeyDevVMKeyDevVMKeyDevVMKeyDevVMKey00"
	testOffKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIStoppedKeyStoppedKeyStoppedKeyStoppedK00"
)

func newHostKeyManager(t *testing.T, fc *fakeClient) *Manager {
	t.Helper()
	conn, err := db.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := db.MigrateState(conn); err != nil {
		t.Fatal(err)
	}
	return &Manager{
		DB:         conn,
		SSHDir:     t.TempDir(),
		OpenClient: func() (Client, error) { return fc, nil },
	}
}

func TestSyncBackfillsAndPinsHostKeys(t *testing.T) {
	fc := &fakeClient{
		status:  map[string]string{GatewayName: "Running", "dev": "Running", "off": "Stopped"},
		hostKey: map[string]string{GatewayName: testGWKey, "dev": testDevKey, "off": testOffKey},
	}
	m := newHostKeyManager(t, fc)
	for name, ip := range map[string]string{"dev": "10.202.0.11", "off": "10.202.0.12"} {
		if _, _, err := db.PutVM(m.DB, name, ip); err != nil {
			t.Fatal(err)
		}
	}

	if err := m.syncSSHConfig(context.Background()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(m.SSHDir, sshconfig.KnownHostsFile))
	if err != nil {
		t.Fatal(err)
	}
	kh := string(raw)
	if !strings.Contains(kh, "jetty-gw,10.201.0.2 "+testGWKey+"\n") {
		t.Errorf("gateway key not pinned under alias and IP:\n%s", kh)
	}
	if !strings.Contains(kh, "dev,10.202.0.11 "+testDevKey+"\n") {
		t.Errorf("dev key not pinned under alias and IP:\n%s", kh)
	}
	if strings.Contains(kh, testOffKey) {
		t.Errorf("stopped VM should not be read:\n%s", kh)
	}
	row, _ := db.GetVM(m.DB, "dev")
	if row.SSHHostKey != testDevKey {
		t.Errorf("dev key not recorded: %q", row.SSHHostKey)
	}

	// Recorded keys are reused, not re-read.
	fc.execs = nil
	if err := m.syncSSHConfig(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, e := range fc.execs {
		if !strings.HasPrefix(e, "off:") {
			t.Errorf("re-read a recorded key: %s", e)
		}
	}

	// Deleting a VM drops its pin on the next sync.
	if _, err := db.DeleteVM(m.DB, "dev"); err != nil {
		t.Fatal(err)
	}
	if err := m.syncSSHConfig(context.Background()); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(filepath.Join(m.SSHDir, sshconfig.KnownHostsFile))
	if strings.Contains(string(raw), testDevKey) {
		t.Errorf("deleted VM still pinned:\n%s", raw)
	}
}

func TestResyncOnlyWhenManaged(t *testing.T) {
	fc := &fakeClient{
		status:  map[string]string{GatewayName: "Running"},
		hostKey: map[string]string{GatewayName: testGWKey},
	}
	m := newHostKeyManager(t, fc)
	if err := m.ResyncSSHConfig(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.SSHDir, sshconfig.ConfigFile)); !os.IsNotExist(err) {
		t.Fatalf("resync created jetty_config for an unmanaged ~/.ssh: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.SSHDir, "config")); !os.IsNotExist(err) {
		t.Fatalf("resync touched ~/.ssh/config: %v", err)
	}

	if err := os.WriteFile(filepath.Join(m.SSHDir, sshconfig.ConfigFile), []byte("Host jetty-gw\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.ResyncSSHConfig(context.Background()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(m.SSHDir, sshconfig.KnownHostsFile))
	if err != nil || !strings.Contains(string(raw), testGWKey) {
		t.Fatalf("resync did not pin the gateway key: %v\n%s", err, raw)
	}
}

func TestPutVMReRegistrationClearsHostKey(t *testing.T) {
	m := newHostKeyManager(t, &fakeClient{})
	if _, _, err := db.PutVM(m.DB, "dev", "10.202.0.11"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetVMHostKey(m.DB, "dev", testDevKey); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.PutVM(m.DB, "dev", "10.202.0.20"); err != nil {
		t.Fatal(err)
	}
	row, _ := db.GetVM(m.DB, "dev")
	if row.SSHHostKey != "" {
		t.Errorf("re-registration kept the old host key %q", row.SSHHostKey)
	}
}
