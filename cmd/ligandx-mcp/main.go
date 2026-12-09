package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/google/uuid"
	"github.com/zalando/go-keyring"
)

const service = "com.ligandx.mcp.v1"

var profileName = regexp.MustCompile("^[a-zA-Z0-9_-]{1,48}$")
var containerID = regexp.MustCompile("^[a-f0-9]{64}$")

type install struct {
	Host      string
	Project   string
	Directory string
}

type profile struct {
	ID      string
	Seed    string
	Install install
}

func localHost(ctx context.Context) (string, error) {
	host := os.Getenv("DOCKER_HOST")
	if host == "" || os.Getenv("DOCKER_CONTEXT") != "" {
		output, err := exec.CommandContext(ctx, "docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}").Output()
		if err != nil {
			return "", errors.New("could not resolve the local Docker context")
		}
		host = strings.TrimSpace(string(output))
	}
	if !strings.HasPrefix(host, "unix:///") && !strings.HasPrefix(host, "npipe:////./pipe/") {
		return "", errors.New("Ligand-X MCP requires a local Docker socket")
	}
	return host, nil
}

func docker(ctx context.Context, host string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "docker", append([]string{"--host", host}, args...)...)
	for _, item := range os.Environ() {
		name, _, _ := strings.Cut(item, "=")
		if strings.EqualFold(name, "DOCKER_CONTEXT") || strings.EqualFold(name, "DOCKER_HOST") {
			continue
		}
		cmd.Env = append(cmd.Env, item)
	}
	return cmd
}

func gateway(ctx context.Context, target install) (string, install, error) {
	template := `{{.ID}}{{"\t"}}{{.Label "com.docker.compose.project"}}{{"\t"}}{{.Label "com.docker.compose.project.working_dir"}}`
	args := []string{"ps", "--no-trunc", "--filter", "label=com.docker.compose.service=gateway", "--filter", "label=com.docker.compose.project.working_dir", "--format", template}
	if target.Project != "" {
		args = append(args, "--filter", "label=com.docker.compose.project="+target.Project)
	}
	if target.Directory != "" {
		args = append(args, "--filter", "label=com.docker.compose.project.working_dir="+target.Directory)
	}
	output, err := docker(ctx, target.Host, args...).Output()
	if err != nil {
		return "", target, errors.New("could not list local Docker gateways")
	}
	rows := strings.Split(strings.TrimSpace(string(output)), "\n")
	fields := strings.Split(rows[0], "\t")
	if len(rows) != 1 || len(fields) != 3 || !containerID.MatchString(fields[0]) || fields[1] == "" || fields[2] == "" {
		return "", target, errors.New("expected one running Ligand-X gateway; start the intended install or specify --project when pairing")
	}
	return fields[0], install{target.Host, fields[1], fields[2]}, nil
}

func load(name string) (profile, error) {
	var p profile
	value, err := keyring.Get(service, name)
	if err != nil {
		return p, err
	}
	if json.Unmarshal([]byte(value), &p) != nil {
		return p, errors.New("invalid stored profile")
	}
	return p, nil
}

func pair(name, project string) error {
	p, err := load(name)
	if errors.Is(err, keyring.ErrNotFound) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		host, err := localHost(ctx)
		if err != nil {
			return err
		}
		target := install{Host: host, Project: project}
		if project == "" {
			target.Directory = os.Getenv("LIGANDX_RUNTIME_DIR")
			if target.Directory == "" {
				dir, err := os.UserConfigDir()
				if err != nil {
					return err
				}
				target.Directory = filepath.Join(dir, "ligandx-launcher", "runtime")
			}
			target.Directory, err = filepath.Abs(target.Directory)
			if err != nil {
				return err
			}
		}
		_, target, err = gateway(ctx, target)
		if err != nil {
			return err
		}
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		id, err := uuid.NewRandom()
		if err != nil {
			return err
		}
		p = profile{id.String(), hex.EncodeToString(key.Seed()), target}
		data, err := json.Marshal(p)
		if err != nil {
			return err
		}
		if err := keyring.Set(service, name, string(data)); err != nil {
			return errors.New("could not save the profile in the OS credential store")
		}
	} else if err != nil {
		return errors.New("could not read the OS credential store")
	}
	seed, err := hex.DecodeString(p.Seed)
	if err != nil || len(seed) != ed25519.SeedSize {
		return errors.New("invalid stored signing key")
	}
	key := ed25519.NewKeyFromSeed(seed)
	path, err := os.Executable()
	if err != nil {
		return err
	}
	fmt.Printf("Paste this code into Ligand-X Agents → Pair local assistant:\nLX1.%s.%x\n", p.ID, key.Public())
	config, err := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"ligandx": map[string]any{
		"command": path, "args": []string{"serve", "--profile", name},
	}}}, "", "  ")
	if err != nil {
		return err
	}
	fmt.Printf("\nAssistant configuration:\n%s\n", config)
	return nil
}

func serve(p profile, input io.Reader, output, diagnostics io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	host, err := localHost(ctx)
	if err != nil {
		return err
	}
	if host != p.Install.Host {
		return errors.New("select the Docker context used when you paired this profile")
	}
	id, _, err := gateway(ctx, p.Install)
	if err != nil {
		return err
	}
	args := []string{"exec", id, "python", "-m", "gateway.agent_mcp", "--supports-paired-stdin"}
	probe, err := docker(ctx, host, args...).Output()
	if err != nil || strings.TrimSpace(string(probe)) != "ligandx-paired-stdin-v1" {
		return errors.New("update Ligand-X to a gateway that supports durable MCP pairing")
	}
	var bootstrap bytes.Buffer
	if err := json.NewEncoder(&bootstrap).Encode(map[string]any{"version": 1, "credential_id": p.ID, "signing_key": p.Seed}); err != nil {
		return err
	}
	cmd := docker(context.Background(), host, "exec", "-i", id, "python", "-m", "gateway.agent_mcp", "--paired-stdin")
	cmd.Stdin = io.MultiReader(&bootstrap, input)
	cmd.Stdout = output
	cmd.Stderr = diagnostics
	cmd.WaitDelay = 2 * time.Second
	return cmd.Run()
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: ligandx-mcp pair|serve|forget --profile NAME")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	name := flags.String("profile", "default", "local connection profile")
	project := flags.String("project", "", "Compose project to pair with")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 || !profileName.MatchString(*name) {
		return errors.New("invalid profile name or arguments")
	}
	if args[0] == "serve" {
		p, err := load(*name)
		if err != nil {
			return errors.New("profile unavailable; unlock your OS credential store or run ligandx-mcp pair")
		}
		return serve(p, os.Stdin, os.Stdout, os.Stderr)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir = filepath.Join(dir, "ligandx-mcp")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(dir, strings.ToLower(*name)+".lock"))
	if err := lock.Lock(); err != nil {
		return err
	}
	defer lock.Close()
	switch args[0] {
	case "pair":
		return pair(*name, *project)
	case "forget":
		if err := keyring.Delete(service, *name); err != nil && !errors.Is(err, keyring.ErrNotFound) {
			return err
		}
		fmt.Fprintln(os.Stderr, "Revoke the former connection in Ligand-X Agents to end its authorization.")
		return nil
	default:
		return errors.New("unknown command; use pair, serve, or forget")
	}
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
