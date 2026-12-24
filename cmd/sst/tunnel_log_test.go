package main

import (
	"os"
	"testing"
)

func TestSudoLogPathKeepsExplicitLog(t *testing.T) {
	if got := sudoLogPath("/proj/.sst/log/tunnel.log"); got != "/proj/.sst/log/tunnel_sudo.log" {
		t.Fatalf("unexpected sudo log path %q", got)
	}
}

func TestSudoLogPathWithoutSSTLogIsUniqueAndNotPreCreated(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	first := sudoLogPath("")
	second := sudoLogPath("")
	if first == "" {
		t.Fatal("root tunnel would get an empty SST_LOG and fall back to a per-second temp file")
	}
	if first == second {
		t.Fatalf("expected unique sudo log paths, both were %q", first)
	}
	for _, p := range []string{first, second} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("sudo log %q should not exist before the root process creates it (err=%v)", p, err)
		}
	}
}
