package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPacmanPassthroughArgs(t *testing.T) {
	cases := []struct {
		args     []string
		want     []string
		wantPass bool
	}{
		{[]string{"-S", "pacman"}, []string{"-S", "pacman"}, true},
		{[]string{"--config", "/etc/pacman.conf", "-Ss", "term"}, []string{"--config", "/etc/pacman.conf", "-Ss", "term"}, true},
		{[]string{"--config", "/tmp/zacman.toml", "pacman", "-Ss", "term"}, []string{"-Ss", "term"}, true},
		{[]string{"pacman", "--help"}, []string{"--help"}, true},
		{[]string{"--no-color", "-S", "foo"}, []string{"-S", "foo"}, true},
		{[]string{"-S", "foo", "--no-color"}, []string{"-S", "foo"}, true},
		{[]string{"--config", "/tmp/zacman.toml", "diff"}, nil, false},
		{[]string{"install", "git"}, nil, false},
	}
	for _, tc := range cases {
		got, ok := pacmanPassthroughArgs(tc.args)
		if ok != tc.wantPass || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("pacmanPassthroughArgs(%#v) = %#v, %v; want %#v, %v", tc.args, got, ok, tc.want, tc.wantPass)
		}
	}
}

func TestSystemctlPassthroughArgsCompleteness(t *testing.T) {
	cases := []struct {
		args     []string
		want     []string
		wantPass bool
	}{
		{[]string{"systemctl", "--user", "status", "sshd"}, []string{"--user", "status", "sshd"}, true},
		{[]string{"systemctl"}, []string{}, true},
		{[]string{"systemctl", "--no-color", "--version"}, []string{"--version"}, true},
		{[]string{"--user", "list-units"}, []string{"--user", "list-units"}, true},
		{[]string{"-l", "--no-pager", "list-units", "--all"}, []string{"-l", "--no-pager", "list-units", "--all"}, true},
		{[]string{"-n", "20", "status", "sshd"}, []string{"-n", "20", "status", "sshd"}, true},
		{[]string{"-S", "pacman"}, nil, false},
		{[]string{"-Qi", "pacman"}, nil, false},
		{[]string{"--config", "/etc/pacman.conf", "-Ss", "term"}, nil, false},
		{[]string{"--config", "/etc/pacman.conf", "pacman", "-Ss", "term"}, nil, false},
		{[]string{"ctl", "--user", "list-units"}, []string{"--user", "list-units"}, true},
		{[]string{"ctl", "list-units", "--all"}, []string{"list-units", "--all"}, true},
		{[]string{"ctl", "--no-color", "list-units"}, []string{"list-units"}, true},
		{[]string{"ctl", "status"}, []string{"status"}, true},
		{[]string{"ctl", "status", "sshd", "docker"}, []string{"status", "sshd", "docker"}, true},
		{[]string{"ctl", "enable", "sshd", "docker"}, []string{"enable", "sshd", "docker"}, true},
		{[]string{"ctl", "enable", "--force", "sshd"}, []string{"enable", "--force", "sshd"}, true},
		{[]string{"ctl", "enable", "--now", "sshd"}, nil, false},
		{[]string{"ctl", "start", "--no-block", "sshd"}, nil, false},
		{[]string{"ctl", "restart", "sshd"}, nil, false},
		{[]string{"ctl", "help", "status"}, []string{"help", "status"}, true},
		{[]string{"ctl", "daemon-reload"}, []string{"daemon-reload"}, true},
		{[]string{"list-units", "--all"}, []string{"list-units", "--all"}, true},
		{[]string{"enable", "--now", "sshd"}, []string{"enable", "--now", "sshd"}, true},
		{[]string{"daemon-reexec"}, []string{"daemon-reexec"}, true},
		{[]string{"status", "sshd"}, []string{"status", "sshd"}, true},
		{[]string{"status", "--full", "sshd"}, []string{"status", "--full", "sshd"}, true},
		{[]string{"status"}, nil, false},
		{[]string{"status", "--config", "/tmp/zacman.toml"}, nil, false},
		{[]string{"status", "--help"}, nil, false},
		{[]string{"status", "-h"}, nil, false},
		{[]string{"status", "--no-color", "sshd"}, []string{"status", "sshd"}, true},
		{[]string{"--config", "/tmp/zacman.toml", "systemctl", "daemon-reload"}, []string{"daemon-reload"}, true},
		{[]string{"plan"}, nil, false},
		{[]string{"run", "npx", "eslint"}, nil, false},
	}
	for _, tc := range cases {
		got, ok := systemctlPassthroughArgs(tc.args)
		if ok != tc.wantPass || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("systemctlPassthroughArgs(%#v) = %#v, %v; want %#v, %v", tc.args, got, ok, tc.want, tc.wantPass)
		}
	}
}

func TestRunForwardsNativeSystemctlArgs(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "systemctl")
	capture := filepath.Join(dir, "args.txt")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$SYSTEMCTL_CAPTURE\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SYSTEMCTL_CAPTURE", capture)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"systemctl", "--user", "status", "--full", "sshd"}, "--user\nstatus\n--full\nsshd\n"},
		{[]string{"enable", "--now", "sshd"}, "enable\n--now\nsshd\n"},
		{[]string{"status", "sshd"}, "status\nsshd\n"},
	}
	for _, tc := range cases {
		if err := New("test").Run(tc.args); err != nil {
			t.Fatalf("Run(%#v): %v", tc.args, err)
		}
		got, err := os.ReadFile(capture)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tc.want {
			t.Errorf("Run(%#v) forwarded %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestRunForwardsPacmanPackageNamedPacman(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "pacman")
	capture := filepath.Join(dir, "args.txt")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$PACMAN_CAPTURE\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PACMAN_CAPTURE", capture)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := New("test").Run([]string{"-S", "pacman"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != "-S\npacman" {
		t.Fatalf("forwarded args = %q", got)
	}
}
