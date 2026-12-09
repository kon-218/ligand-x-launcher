package launcher

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

const mcpProfile = "default"

var pairingCodeLine = regexp.MustCompile(`(?m)^LX1\.[0-9a-f-]{36}\.[0-9a-f]{64}\r?$`)

func mcpHelperPath() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "linux" {
		// Inside an AppImage, os.Executable is on a temporary mount.
		if image := os.Getenv("APPIMAGE"); filepath.IsAbs(image) {
			executable = image
		}
	}
	return findMCPHelper(filepath.Dir(executable), runtime.GOOS)
}

func findMCPHelper(dir, platform string) (string, error) {
	var names []string
	switch platform {
	case "linux":
		names = []string{"ligandx-mcp-linux-amd64", "ligandx-mcp"}
	case "windows":
		names = []string{"ligandx-mcp-windows-amd64.exe", "ligandx-mcp.exe"}
	default:
		return "", errors.New("Launcher setup is available on Linux and Windows")
	}
	for _, name := range names {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if platform == "linux" && info.Mode()&0100 == 0 {
			if err := os.Chmod(path, info.Mode().Perm()|0100); err != nil {
				return "", errors.New("Could not make the MCP helper executable. Move the launcher and helper to a folder you own")
			}
		}
		return path, nil
	}
	return "", errors.New("Put the Ligand-X MCP helper from the same release beside the launcher, then try again")
}

// PrepareMCPPairing copies only the public pairing code and opens the app for consent.
func (a *App) PrepareMCPPairing() error {
	helper, err := mcpHelperPath()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, helper, "pair", "--profile", mcpProfile)
	cmd.Env = append(cmd.Environ(), "LIGANDX_RUNTIME_DIR="+a.projectPath)
	output, err := cmd.Output()
	if err != nil {
		return errors.New("Could not prepare pairing. Start Ligand-X and unlock your operating system credential store, then try again")
	}
	code := strings.TrimSpace(pairingCodeLine.FindString(string(output)))
	if code == "" {
		return errors.New("The MCP helper did not return a pairing code. Use the helper from the same release")
	}
	if err := wailsRuntime.ClipboardSetText(a.ctx, code); err != nil {
		return errors.New("Could not copy the pairing code to the clipboard")
	}
	a.OpenFrontend()
	return nil
}

func claudeMCPArgs(helper string) []string {
	return []string{"mcp", "add", "--transport", "stdio", "--scope", "user", "ligandx", "--", helper, "serve", "--profile", mcpProfile}
}

func claudeExecutable() (string, error) {
	if path, err := exec.LookPath("claude"); err == nil {
		return path, nil
	}
	// A launcher started from the desktop may not inherit the shell's PATH.
	if home, err := os.UserHomeDir(); err == nil {
		name := "claude"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		path := filepath.Join(home, ".local", "bin", name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() &&
			(runtime.GOOS == "windows" || info.Mode()&0100 != 0) {
			return path, nil
		}
	}
	return "", errors.New("Install Claude Code, then reopen the launcher so it can find Claude Code")
}

// InstallMCPInClaudeCode uses Claude Code's supported registration command.
func (a *App) InstallMCPInClaudeCode() error {
	helper, err := mcpHelperPath()
	if err != nil {
		return err
	}
	claude, err := claudeExecutable()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, claude, claudeMCPArgs(helper)...).Run(); err != nil {
		return errors.New("Claude Code could not add Ligand-X. Check whether a connector named ligandx is already installed")
	}
	return nil
}
