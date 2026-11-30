// Package sshconfig writes Jetty's ~/.ssh/jetty_config fragment and ~/.ssh/jetty_known_hosts
// without touching user blocks or the user's own known_hosts.
package sshconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// ConfigFile is the generated OpenSSH config fragment included from ~/.ssh/config.
	ConfigFile = "jetty_config"
	// KnownHostsFile holds the host keys jettyd pinned over LXD exec.
	KnownHostsFile = "jetty_known_hosts"
)

var (
	hostOrMatchRe = regexp.MustCompile(`(?i)^\s*(?:Host|Match)\s+`)
	// knownHostNameRe accepts the literal names and IPv4 addresses Jetty generates; no wildcards.
	knownHostNameRe = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)
	knownHostKeyRe  = regexp.MustCompile(`^[A-Za-z0-9@._+-]+ [A-Za-z0-9+/=]+$`)
)

// KnownHost is one pinned SSH host key and the names ssh looks it up under
// (a HostKeyAlias, a HostName, or the address given to ssh/-J).
type KnownHost struct {
	Names []string
	Key   string
}

func atomicWrite(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// knownHostsBlock renders the jetty_known_hosts file and the jetty_config block that makes ssh
// consult it for those hosts. Entries with names or keys outside the expected shape are skipped.
func knownHostsBlock(known []KnownHost, knownHostsPath string) (file, block string) {
	var lines, patterns []string
	for _, kh := range known {
		if !knownHostKeyRe.MatchString(kh.Key) {
			continue
		}
		var names []string
		for _, n := range kh.Names {
			if knownHostNameRe.MatchString(n) {
				names = append(names, n)
			}
		}
		if len(names) == 0 {
			continue
		}
		lines = append(lines, strings.Join(names, ",")+" "+kh.Key)
		patterns = append(patterns, names...)
	}
	file = "# Managed by jettyd from host keys read over LXD; manual edits are overwritten.\n" +
		strings.Join(lines, "\n")
	if len(patterns) == 0 {
		return file, ""
	}
	// Keep OpenSSH's default user files first so keys the user accepted still count and new ones are
	// recorded there, never in the managed file.
	block = fmt.Sprintf("Host %s\n  UserKnownHostsFile ~/.ssh/known_hosts ~/.ssh/known_hosts2 \"%s\"\n",
		strings.Join(patterns, " "), knownHostsPath)
	return file, block
}

// WriteJettyConfig writes ~/.ssh/jetty_known_hosts and ~/.ssh/jetty_config (fragment plus a block pointing
// the pinned hosts at jetty_known_hosts), then prepends Include jetty_config to ~/.ssh/config if absent.
func WriteJettyConfig(fragment string, known []KnownHost, sshDir string) (string, error) {
	if sshDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		sshDir = filepath.Join(home, ".ssh")
	}
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		return "", err
	}
	fragmentPath := filepath.Join(sshDir, ConfigFile)
	knownHostsPath := filepath.Join(sshDir, KnownHostsFile)
	configPath := filepath.Join(sshDir, "config")
	khFile, khBlock := knownHostsBlock(known, knownHostsPath)
	// Write the keys before the config that references them.
	if err := atomicWrite(knownHostsPath, strings.TrimRight(khFile, "\r\n")+"\n"); err != nil {
		return "", err
	}
	content := strings.TrimRight(fragment, "\r\n") + "\n"
	if khBlock != "" {
		content = khBlock + "\n" + content
	}
	if err := atomicWrite(fragmentPath, content); err != nil {
		return "", err
	}

	raw, err := os.ReadFile(configPath)
	existing := ""
	if err == nil {
		existing = string(raw)
	}
	hasGlobalInclude := false
	for _, line := range strings.Split(existing, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if hostOrMatchRe.MatchString(line) {
			break
		}
		fields := strings.Fields(trimmed)
		if len(fields) >= 2 && strings.ToLower(fields[0]) == "include" {
			for _, pat := range fields[1:] {
				pat = strings.Trim(pat, `"'`)
				if filepath.Base(pat) == "jetty_config" {
					hasGlobalInclude = true
					break
				}
			}
			if hasGlobalInclude {
				break
			}
		}
	}
	if !hasGlobalInclude {
		prefix := "Include jetty_config\n"
		if existing != "" && !strings.HasPrefix(existing, "\n") {
			prefix += "\n"
		}
		if err := atomicWrite(configPath, prefix+existing); err != nil {
			return "", err
		}
	} else if _, err := os.Stat(configPath); err == nil {
		_ = os.Chmod(configPath, 0o600)
	}
	return fragmentPath, nil
}
