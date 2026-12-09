package launcher

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) mcpProfile(client string) (string, error) {
	if client != "claude" && client != "codex" {
		return "", errors.New("Choose Claude Code or Codex")
	}
	path, err := filepath.Abs(a.projectPath)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	digest := sha256.Sum256([]byte(path))
	return fmt.Sprintf("%s-%x", client, digest[:8]), nil
}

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
		info, err := os.Lstat(path)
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
	return "", errors.New("Put the official Ligand-X MCP helper from the same release beside the launcher, then try again")
}

// PrepareMCPPairing copies only the public pairing code and opens the app for consent.
func (a *App) PrepareMCPPairing(client string) error {
	profile, err := a.mcpProfile(client)
	if err != nil {
		return err
	}
	helper, err := mcpHelperPath()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, helper, "pair", "--profile", profile)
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

func claudeMCPArgs(helper, profile string) []string {
	return []string{"mcp", "add", "--transport", "stdio", "--scope", "user", "ligandx", "--", helper, "serve", "--profile", profile}
}

func assistantExecutable(client string) (string, error) {
	if path, err := exec.LookPath(client); err == nil {
		return path, nil
	}
	// A launcher started from the desktop may not inherit the shell's PATH.
	if home, err := os.UserHomeDir(); err == nil {
		name := client
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		path := filepath.Join(home, ".local", "bin", name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() &&
			(runtime.GOOS == "windows" || info.Mode()&0100 != 0) {
			return path, nil
		}
	}
	return "", errors.New("Install the selected assistant CLI, or use its desktop MCP settings")
}

type MCPDesktopSettings struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

// MCPDesktopConfig returns only the public command and arguments.
func (a *App) MCPDesktopConfig(client string) (MCPDesktopSettings, error) {
	profile, err := a.mcpProfile(client)
	if err != nil {
		return MCPDesktopSettings{}, err
	}
	helper, err := mcpHelperPath()
	if err != nil {
		return MCPDesktopSettings{}, err
	}
	return MCPDesktopSettings{Command: helper, Args: []string{"serve", "--profile", profile}}, nil
}

func (a *App) InstallMCPAssistant(client string) error {
	profile, err := a.mcpProfile(client)
	if err != nil {
		return err
	}
	helper, err := mcpHelperPath()
	if err != nil {
		return err
	}
	executable, err := assistantExecutable(client)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	args := claudeMCPArgs(helper, profile)
	if client == "codex" {
		// Codex add can replace an existing entry. Check before writing.
		output, err := exec.CommandContext(ctx, executable, "mcp", "list", "--json").Output()
		var servers []struct {
			Name      string
			Enabled   bool
			Transport struct {
				Command string
				Args    []string
			}
		}
		if err != nil || json.Unmarshal(output, &servers) != nil {
			return errors.New("Could not inspect Codex MCP settings. Use the desktop settings instead")
		}
		for _, server := range servers {
			if server.Name != "ligandx" {
				continue
			}
			if server.Enabled && server.Transport.Command == helper && slices.Equal(server.Transport.Args, []string{"serve", "--profile", profile}) {
				return nil
			}
			return errors.New("A Ligand-X entry already exists. Review it in Codex Settings → MCP servers before replacing it")
		}
		args = []string{"mcp", "add", "ligandx", "--", helper, "serve", "--profile", profile}
	}
	if err := exec.CommandContext(ctx, executable, args...).Run(); err != nil {
		return errors.New("Could not add Ligand-X. Check the assistant for an existing ligandx connector")
	}
	return nil
}
