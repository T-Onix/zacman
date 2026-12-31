package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/T-Onix/zacman/internal/config"
	"github.com/T-Onix/zacman/internal/pacman"
	"github.com/T-Onix/zacman/internal/pkgmanager"
	"github.com/T-Onix/zacman/internal/planner"
)

func TestManagerProviderPackagesCoverEveryEcosystem(t *testing.T) {
	for _, kind := range []pkgmanager.Kind{pkgmanager.Flatpak, pkgmanager.UV, pkgmanager.Pip3, pkgmanager.NPM, pkgmanager.Cargo, pkgmanager.Go} {
		if len(managerProviderPackages(kind)) == 0 {
			t.Errorf("no Arch provider package for %s", kind)
		}
	}
	if got := managerProviderPackages(pkgmanager.Pip3); !reflect.DeepEqual(got, []string{"python-pip"}) {
		t.Fatalf("pip3 provider = %#v", got)
	}
}

func TestRemovePlanTargetsKeepsRemainingInstallTargets(t *testing.T) {
	plan := planner.Plan{
		Install:        []string{"a", "b", "c"},
		DesiredMissing: []string{"a", "b", "c"},
		Remove:         []string{"old"},
	}
	got := removePlanTargets(plan, []string{"b"})
	if !reflect.DeepEqual(got.Install, []string{"a", "c"}) || !reflect.DeepEqual(got.DesiredMissing, []string{"a", "c"}) {
		t.Fatalf("remaining plan = %#v", got)
	}
	if !reflect.DeepEqual(got.Remove, []string{"old"}) {
		t.Fatalf("remove list changed: %#v", got.Remove)
	}
}

func TestMissingConfigSourceIsManualNotFatal(t *testing.T) {
	cfg := config.Default()
	cfg.Desktop.Config = []string{"profiles/missing=>~/.config/zacman-test-missing"}
	plan := buildSystemConfigPlan(cfg, filepath.Join(t.TempDir(), "zacman.toml"), false)
	if len(plan.issues()) != 0 {
		t.Fatalf("missing source should not be a fatal issue: %#v", plan.issues())
	}
	if len(plan.copyMissing) != 1 {
		t.Fatalf("copyMissing = %#v, want one entry", plan.copyMissing)
	}
}

func TestApplyExternalPackagesContinuesAfterOneFailure(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "flatpak.log")
	bin := filepath.Join(dir, "flatpak")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$FLATPAK_TEST_LOG\"\ncase \"$*\" in *bad*) exit 1;; esac\nexit 0\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLATPAK_TEST_LOG", logPath)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	plan := externalPlan{Install: []externalInstall{
		{Manager: pkgmanager.Flatpak, Package: "org.example.bad", Scope: "system", Remote: "flathub"},
		{Manager: pkgmanager.Flatpak, Package: "org.example.good", Scope: "system", Remote: "flathub"},
	}}
	notes := applyExternalPackages(plan)
	if len(notes) != 1 || !strings.Contains(notes[0], "org.example.bad") {
		t.Fatalf("notes = %#v, want one failure for Bad", notes)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "org.example.good") || !strings.Contains(string(data), "org.example.bad") {
		t.Fatalf("both packages should be attempted, log:\n%s", data)
	}
}

func TestInstallPacmanBestEffortRetriesIndividually(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "pacman")
	script := "#!/bin/sh\ncase \" $* \" in *\" bad\"*) exit 1;; esac\nexit 0\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	failed, err := installPacmanBestEffort(pacman.Client{Binary: bin}, []string{"good", "bad"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !reflect.DeepEqual(failed, []string{"bad"}) {
		t.Fatalf("failed = %#v, want only bad", failed)
	}
}
