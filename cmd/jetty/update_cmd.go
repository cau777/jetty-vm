package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func runUpdateCmd() error {
	if runtime.GOARCH != "amd64" || runtime.GOOS != "linux" {
		return fmt.Errorf("published Jetty releases currently support linux/amd64 only")
	}

	repo := os.Getenv("JETTY_REPOSITORY")
	if repo == "" {
		repo = "cau777/jetty-vm"
	}
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := updateGet(client, "https://api.github.com/repos/"+repo+"/releases/latest")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var release struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return err
	}
	if release.TagName == "" {
		return fmt.Errorf("release has no version tag")
	}
	urls := make(map[string]string, len(release.Assets))
	for _, asset := range release.Assets {
		urls[asset.Name] = asset.URL
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}

	binaries := []string{"jetty"}
	if _, err := os.Lstat(filepath.Join(binDir, "jetty-desktop")); err == nil {
		binaries = append(binaries, "jetty-desktop")
	} else if !os.IsNotExist(err) {
		return err
	}

	staged := make([]string, 0, len(binaries))
	for _, name := range binaries {
		asset := name + "-linux-amd64"
		path, err := stageUpdateBinary(client, binDir, asset, urls)
		if err != nil {
			return fmt.Errorf("stage %s from %s: %w", name, release.TagName, err)
		}
		defer os.Remove(path)
		staged = append(staged, path)
	}

	// The staged CLI contains the skill for the release being installed.
	output, err := exec.Command(staged[0], "refresh-installed-skill").CombinedOutput()
	if err != nil {
		return fmt.Errorf("refresh skill: %w: %s", err, strings.TrimSpace(string(output)))
	}
	for i, name := range binaries {
		if err := os.Rename(staged[i], filepath.Join(binDir, name)); err != nil {
			return fmt.Errorf("install %s: %w", name, err)
		}
	}
	output, err = exec.Command("systemctl", "--user", "restart", daemonUnitName).CombinedOutput()
	if err != nil {
		return fmt.Errorf("restart Jetty daemon: %w: %s", err, strings.TrimSpace(string(output)))
	}
	fmt.Printf("Updated Jetty installation to %s.\n", release.TagName)
	return nil
}

func updateGet(client *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Jetty-Updater")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s returned %s", url, resp.Status)
	}
	return resp, nil
}

func stageUpdateBinary(client *http.Client, dir, asset string, urls map[string]string) (string, error) {
	sumURL, binURL := urls[asset+".sha256"], urls[asset]
	if sumURL == "" || binURL == "" {
		return "", fmt.Errorf("missing %s or its checksum", asset)
	}
	sumResp, err := updateGet(client, sumURL)
	if err != nil {
		return "", err
	}
	sumBytes, err := io.ReadAll(io.LimitReader(sumResp.Body, 4096))
	sumResp.Body.Close()
	if err != nil {
		return "", err
	}
	expected := strings.Fields(string(sumBytes))
	if len(expected) == 0 || len(expected[0]) != sha256.Size*2 {
		return "", fmt.Errorf("invalid checksum file")
	}

	binResp, err := updateGet(client, binURL)
	if err != nil {
		return "", err
	}
	defer binResp.Body.Close()
	tmp, err := os.CreateTemp(dir, ".jetty-update-*")
	if err != nil {
		return "", err
	}
	path := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			os.Remove(path)
		}
	}()
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(tmp, h), binResp.Body)
	closeErr := tmp.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), expected[0]) {
		return "", fmt.Errorf("checksum verification failed")
	}
	if err := os.Chmod(path, 0o755); err != nil {
		return "", err
	}
	keep = true
	return path, nil
}
