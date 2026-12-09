package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fakeDocker(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires a Unix host")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\nset -eu\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "unix:///test.sock")
}

func TestServeBootstrapsBeforeForwardingStdio(t *testing.T) {
	fakeDocker(t, `
 case "$3" in
 ps) printf '%s\tcustom\t/example\n' aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa ;;
 exec)
  case "${9:-$8}" in
  --supports-paired-stdin) printf 'ligandx-paired-stdin-v1\n';;
  --paired-stdin)
   IFS= read -r bootstrap
   case "$bootstrap" in *'"signing_key":"opaque-secret"'*) ;; *) exit 11;; esac
   case "$*" in *opaque-secret*) exit 12;; esac
   case "$(env)" in *opaque-secret*) exit 13;; esac
   cat ;;
  *) exit 14 ;;
  esac ;;
 *) exit 15 ;;
 esac
 `)
	input := "{\"jsonrpc\":\"2.0\",\"id\":1}\n"
	var output, diagnostics bytes.Buffer
	p := profile{"connection", "opaque-secret", install{"unix:///test.sock", "custom", "/example"}}
	if err := serve(p, strings.NewReader(input), &output, &diagnostics); err != nil {
		t.Fatalf("%v: %s", err, diagnostics.String())
	}
	if output.String() != input {
		t.Fatalf("forwarded %q", output.String())
	}
}

func TestGatewayRefusesAmbiguousMatches(t *testing.T) {
	fakeDocker(t, `printf '%s\tproject\t/example\n' aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb`)
	if _, _, err := gateway(context.Background(), install{Host: "unix:///test.sock"}); err == nil {
		t.Fatal("ambiguous gateway accepted")
	}
}
