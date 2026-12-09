package launcher

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestFindMCPHelperUsesReleaseCompanionBesideLauncher(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux permission check")
	}
	dir := t.TempDir()
	if _, err := findMCPHelper(dir, "linux"); err == nil {
		t.Fatal("missing helper accepted")
	}
	path := filepath.Join(dir, "ligandx-mcp-linux-amd64")
	if err := os.WriteFile(path, []byte("placeholder"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := findMCPHelper(dir, "linux")
	if err != nil || got != path {
		t.Fatalf("got %q, %v; want %q", got, err, path)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("helper was not made executable: %v, %v", info, err)
	}
}

func TestClaudeMCPArgsTreatsHelperPathAsOneArgument(t *testing.T) {
	helper := filepath.Join(t.TempDir(), "path with spaces", "ligandx-mcp")
	want := []string{"mcp", "add", "--transport", "stdio", "--scope", "user", "ligandx", "--", helper, "serve", "--profile", "default"}
	if got := claudeMCPArgs(helper, "default"); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q; want %q", got, want)
	}
}

func TestPairingCodeLineCopiesOnlyPublicCode(t *testing.T) {
	code := "LX1.11111111-1111-4111-8111-111111111111." +
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	output := "Instructions\r\n" + code + "\r\nAssistant configuration\r\n"
	if got := pairingCodeLine.FindString(output); got != code+"\r" {
		t.Fatalf("unexpected selection %q", got)
	}
}

func TestMCPProfileIsBoundToInstallAndAssistant(t *testing.T) {
	a := &App{projectPath: t.TempDir()}
	first, _ := a.mcpProfile("codex")
	again, _ := a.mcpProfile("codex")
	claude, _ := a.mcpProfile("claude")
	a.projectPath = t.TempDir()
	second, _ := a.mcpProfile("codex")
	if first != again || first == claude || first == second {
		t.Fatal("profiles are not stable and isolated")
	}
}
