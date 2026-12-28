package handoff

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	jettyvm "github.com/cau777/jetty-vm"
)

func TestRefreshInstalledSkill(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	installed := []string{".agents/skills", ".codex/skills"}
	for _, dir := range installed {
		target := filepath.Join(home, dir, SkillName)
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := RefreshInstalledSkill(); err != nil {
		t.Fatal(err)
	}
	for _, dir := range append(installed, ".local/share/jetty") {
		for _, rel := range []string{"SKILL.md", "VERSION", "references/antigravity.md"} {
			want, err := jettyvm.Assets.ReadFile(SkillName + "/" + rel)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(home, dir, SkillName, rel)
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s does not match the embedded skill", path)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", SkillName)); !os.IsNotExist(err) {
		t.Fatalf("expected absent Claude skill, got %v", err)
	}
}
