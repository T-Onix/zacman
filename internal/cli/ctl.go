package cli

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/T-Onix/zacman/internal/config"
	"github.com/T-Onix/zacman/internal/services"
	"github.com/T-Onix/zacman/internal/transaction"
)

// showControlConfig displays the persisted startup policy. Runtime start/stop is
// separate from enable/disable policy.
func (a *App) showControlConfig(path string) error {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	policy := servicesWithGreeter(cfg)
	fmt.Fprintln(os.Stdout, paint("lavender", "Zacman")+" "+paint("subtle", "—")+" "+paint("cyan", "systemd controls"))
	fmt.Fprintf(os.Stdout, "Config: %s\n\n", path)
	printUnitPolicy("Enabled on boot (including selected greeter)", policy.Enable, "+", "mint")
	printUnitPolicy("Disabled on boot", policy.Disable, "-", "red")
	fmt.Fprintln(os.Stdout)
	fmt.Fprintln(os.Stdout, paint("subtle", "enable/disable update this policy and call systemctl immediately."))
	fmt.Fprintln(os.Stdout, paint("subtle", "start/stop affect the current runtime only and do not change the TOML policy."))
	return nil
}

func printUnitPolicy(title string, units []string, marker, color string) {
	fmt.Fprintln(os.Stdout, paint("cyan", title)+":")
	if len(units) == 0 {
		fmt.Fprintln(os.Stdout, "  (none)")
		return
	}
	for _, unit := range units {
		fmt.Fprintf(os.Stdout, "  %s %s\n", paint(color, marker), unit)
	}
}

func normalizeCLIUnit(raw string) (string, error) {
	unit := strings.TrimSpace(raw)
	if unit == "" {
		return "", fmt.Errorf("systemd unit name cannot be empty")
	}
	if unit != raw {
		return "", fmt.Errorf("invalid whitespace around systemd unit name %q", raw)
	}
	// `zacman ctl enable sshd` means sshd.service. Full unit names such as
	// NetworkManager.service or docker.socket are left alone.
	if !strings.Contains(unit, ".") {
		unit += ".service"
	}
	if err := config.ValidateServiceUnit(unit); err != nil {
		return "", err
	}
	return unit, nil
}

func (a *App) controlPolicy(path, action, rawUnit string, now bool) error {
	unit, err := normalizeCLIUnit(rawUnit)
	if err != nil {
		return err
	}
	if action != "enable" && action != "disable" {
		return fmt.Errorf("unsupported persistent service action %q", action)
	}
	if err := requireRoot("change systemd service policy and update Zacman's configuration"); err != nil {
		return err
	}
	unlock, err := transaction.AcquireLock("")
	if err != nil {
		return err
	}
	defer unlock()

	cfg, err := config.LoadBase(path)
	if err != nil {
		return err
	}
	manager := services.New()
	status, err := manager.IsEnabled(unit)
	if err != nil {
		return err
	}
	if status == services.Missing {
		return fmt.Errorf("%s does not exist; no TOML or service changes were made", unit)
	}
	if status == services.Masked || status == services.Static {
		return fmt.Errorf("cannot %s %s while its systemd state is %s; no TOML changes were made", action, unit, status)
	}

	if action == "enable" {
		cfg.Services.Enable = addUnit(cfg.Services.Enable, unit)
		cfg.Services.Disable = removeUnit(cfg.Services.Disable, unit)
	} else {
		if isCriticalUnit(unit) {
			fmt.Fprintf(os.Stderr, "%s Disabling %s may disrupt networking, remote access, login, or core system operation.\n", paint("red", "Warning:"), unit)
		}
		cfg.Services.Disable = addUnit(cfg.Services.Disable, unit)
		cfg.Services.Enable = removeUnit(cfg.Services.Enable, unit)
	}
	// Validate the updated policy against referenced inventory settings too;
	// for example, an imported greeter cannot also be placed in services.disable.
	effective, err := config.Load(path)
	if err != nil {
		return err
	}
	effective.Services = cfg.Services
	if err := config.Validate(effective); err != nil {
		return fmt.Errorf("service policy conflicts with the effective Zacman configuration: %w", err)
	}
	if err := config.WriteAtomic(path, cfg); err != nil {
		return fmt.Errorf("could not update %s; systemd was not changed: %w", path, err)
	}

	var actionErr error
	if action == "enable" {
		if now {
			actionErr = manager.EnableNow(unit)
		} else {
			actionErr = manager.Enable(unit)
		}
	} else if now {
		actionErr = manager.DisableNow(unit)
	} else {
		actionErr = manager.Disable(unit)
	}
	if actionErr != nil {
		return fmt.Errorf("policy was saved to %s but systemctl %s %s failed; retry with 'sudo zacman init': %w", path, action, unit, actionErr)
	}
	if action == "enable" {
		fmt.Fprintf(os.Stdout, "%s Enabled %s and recorded it in services.enable.\n", paint("mint", "✓"), unit)
	} else {
		fmt.Fprintf(os.Stdout, "%s Disabled %s and recorded it in services.disable.\n", paint("mint", "✓"), unit)
	}
	return nil
}

func (a *App) controlRuntime(action, rawUnit string, noBlock bool) error {
	unit, err := normalizeCLIUnit(rawUnit)
	if err != nil {
		return err
	}
	if action != "status" {
		if err := requireRoot("change the runtime state of systemd units"); err != nil {
			return err
		}
		unlock, err := transaction.AcquireLock("")
		if err != nil {
			return err
		}
		defer unlock()
	}
	manager := services.New()
	switch action {
	case "start":
		if noBlock {
			err = manager.Invoke("start", "--no-block", unit)
		} else {
			err = manager.Start(unit)
		}
	case "stop":
		if noBlock {
			err = manager.Invoke("stop", "--no-block", unit)
		} else {
			err = manager.Stop(unit)
		}
	case "restart":
		if noBlock {
			err = manager.Invoke("restart", "--no-block", unit)
		} else {
			err = manager.Invoke("restart", unit)
		}
	case "status":
		err = manager.Status(unit)
	default:
		return fmt.Errorf("unsupported runtime service action %q", action)
	}
	if err != nil {
		return err
	}
	if action != "status" {
		fmt.Fprintf(os.Stdout, "%s %s %s. The TOML startup policy was not changed.\n", paint("mint", "✓"), strings.ToUpper(action[:1])+action[1:], unit)
	}
	return nil
}

func addUnit(values []string, unit string) []string {
	out := append([]string(nil), values...)
	found := false
	for _, value := range out {
		if value == unit {
			found = true
			break
		}
	}
	if !found {
		out = append(out, unit)
	}
	sort.Strings(out)
	return out
}

func removeUnit(values []string, unit string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value != unit {
			out = append(out, value)
		}
	}
	return out
}

// systemctlTopLevelCommands are systemctl verbs accepted directly as Zacman
// commands, mirroring top-level Pacman flags such as `zacman -S`. status and
// help stay Zacman commands; use `zacman ctl status`/`zacman ctl help` or the
// explicit `zacman systemctl ...` namespace for those.
var systemctlTopLevelCommands = map[string]bool{
	"list-units": true, "list-automounts": true, "list-paths": true,
	"list-sockets": true, "list-timers": true, "is-active": true,
	"is-failed": true, "show": true, "cat": true, "list-dependencies": true,
	"start": true, "stop": true, "reload": true, "restart": true,
	"try-restart": true, "enqueue-marked": true, "reload-or-restart": true,
	"try-reload-or-restart": true, "isolate": true, "kill": true,
	"clean": true, "freeze": true, "thaw": true, "set-property": true,
	"bind": true, "mount-image": true, "service-log-level": true,
	"service-log-target": true, "reset-failed": true, "whoami": true,
	"list-unit-files": true, "enable": true, "disable": true, "reenable": true,
	"preset": true, "preset-all": true, "is-enabled": true, "mask": true,
	"unmask": true, "link": true, "revert": true, "add-wants": true,
	"add-requires": true, "edit": true, "get-default": true,
	"set-default": true, "list-machines": true, "list-jobs": true,
	"cancel": true, "show-environment": true, "set-environment": true,
	"unset-environment": true, "import-environment": true,
	"daemon-reload": true, "daemon-reexec": true, "log-level": true,
	"log-target": true, "service-watchdogs": true, "is-system-running": true,
	"default": true, "rescue": true, "emergency": true, "halt": true,
	"poweroff": true, "reboot": true, "kexec": true, "soft-reboot": true,
	"exit": true, "switch-root": true, "sleep": true, "suspend": true,
	"hibernate": true, "hybrid-sleep": true, "suspend-then-hibernate": true,
	"force-reload": true, "condrestart": true,
}

// systemctlPassthroughArgs forwards native systemctl invocations through either
// `zacman systemctl ...`, top-level systemctl verbs/options, or unmanaged
// `zacman ctl` actions. Managed ctl actions stay with Cobra so TOML policy stays
// in sync.
func systemctlPassthroughArgs(args []string) ([]string, bool) {
	start := 0
	for start < len(args) {
		switch {
		case args[start] == "--config":
			if start+1 >= len(args) {
				return nil, false
			}
			start += 2
		case strings.HasPrefix(args[start], "--config=") || args[start] == "--no-color":
			start++
		default:
			goto parsed
		}
	}
	return nil, false
parsed:
	if start >= len(args) {
		return nil, false
	}
	arg := args[start]
	if arg == "systemctl" {
		return stripNoColor(args[start+1:]), true
	}
	if arg == "ctl" {
		rest := stripNoColor(args[start+1:])
		if len(rest) == 0 || isManagedCtlInvocation(rest) {
			return nil, false
		}
		return rest, true
	}
	// Keep Zacman's own long help/version and bare status/help commands.
	if arg == "--help" || arg == "--version" || arg == "help" || arg == "-h" {
		return nil, false
	}
	i := start
	for i < len(args) {
		if args[i] == "--no-color" {
			i++
			continue
		}
		if !strings.HasPrefix(args[i], "-") || args[i] == "-" {
			break
		}
		next, ok := systemctlOptionEnd(args, i)
		if !ok {
			return nil, false
		}
		i = next
	}
	if i >= len(args) {
		return nil, false
	}
	arg = args[i]
	if arg == "status" {
		if i > start || statusHasSystemctlArgs(args[i+1:]) {
			return stripNoColor(args[start:]), true
		}
		return nil, false
	}
	if systemctlTopLevelCommands[arg] && !isZacmanCommand(arg) {
		return stripNoColor(args[start:]), true
	}
	return nil, false
}

var systemctlValueOptions = map[string]bool{
	"-C": true, "--capsule": true, "-H": true, "--host": true,
	"-M": true, "--machine": true, "-t": true, "--type": true,
	"--state": true, "-p": true, "--property": true, "-P": true,
	"--job-mode": true, "--check-inhibitors": true, "-s": true,
	"--signal": true, "--kill-whom": true, "--kill-value": true,
	"--kill-subgroup": true, "--what": true, "--message": true,
	"--legend": true, "--preset-mode": true, "--root": true,
	"--image": true, "--image-policy": true, "-n": true, "--lines": true,
	"-o": true, "--output": true, "--boot-loader-menu": true,
	"--boot-loader-entry": true, "--reboot-argument": true,
	"--kernel-cmdline": true, "--timestamp": true, "--drop-in": true,
	"--when": true,
}

var systemctlBoolOptions = map[string]bool{
	"--system": true, "--user": true, "--failed": true, "-a": true,
	"--all": true, "-l": true, "--full": true, "-r": true, "--recursive": true,
	"--reverse": true, "--before": true, "--after": true,
	"--with-dependencies": true, "-T": true, "--show-transaction": true,
	"--show-types": true, "--value": true, "-i": true, "--now": true,
	"--dry-run": true, "-q": true, "--quiet": true, "-v": true,
	"--verbose": true, "--no-warn": true, "--wait": true, "--no-block": true,
	"--no-wall": true, "--no-reload": true, "--no-pager": true,
	"--no-ask-password": true, "--global": true, "--runtime": true,
	"-f": true, "--force": true, "--firmware-setup": true,
	"--kernel-cmdline-reuse": true, "--plain": true, "--read-only": true,
	"--mkdir": true, "--marked": true, "--stdin": true, "--no-legend": true,
}

// systemctlOptionEnd returns the next argv index after one systemctl option.
func systemctlOptionEnd(args []string, i int) (int, bool) {
	arg := args[i]
	if strings.HasPrefix(arg, "--") {
		name := strings.SplitN(arg, "=", 2)[0]
		if strings.Contains(arg, "=") {
			if systemctlValueOptions[name] || systemctlBoolOptions[name] {
				return i + 1, true
			}
			return 0, false
		}
		if systemctlBoolOptions[name] {
			return i + 1, true
		}
		if systemctlValueOptions[name] {
			if i+1 >= len(args) {
				return 0, false
			}
			return i + 2, true
		}
		return 0, false
	}
	shorts := arg[1:]
	for j := 0; j < len(shorts); j++ {
		name := "-" + string(shorts[j])
		if systemctlBoolOptions[name] {
			continue
		}
		if systemctlValueOptions[name] {
			if j+1 < len(shorts) {
				return i + 1, true
			}
			if i+1 >= len(args) {
				return 0, false
			}
			return i + 2, true
		}
		return 0, false
	}
	return i + 1, true
}

func isManagedCtlInvocation(rest []string) bool {
	if len(rest) == 0 {
		return false
	}
	switch rest[0] {
	case "-h", "--help":
		return true
	case "list", "ls":
		for _, arg := range rest[1:] {
			if arg == "-h" || arg == "--help" {
				return true
			}
			if strings.HasPrefix(arg, "-") {
				return false
			}
		}
		return len(rest) == 1
	case "enable", "disable":
		return managedUnitInvocation(rest[1:], map[string]bool{"--now": true})
	case "start", "stop", "restart":
		return managedUnitInvocation(rest[1:], map[string]bool{"--no-block": true})
	case "status":
		return managedUnitInvocation(rest[1:], nil)
	default:
		return false
	}
}

func managedUnitInvocation(args []string, allowedFlags map[string]bool) bool {
	units := 0
	for _, arg := range args {
		if arg == "-h" || arg == "--help" {
			return true
		}
		if strings.HasPrefix(arg, "-") {
			name := strings.SplitN(arg, "=", 2)[0]
			if !allowedFlags[name] {
				return false
			}
			continue
		}
		units++
	}
	return units == 1
}

func statusHasSystemctlArgs(args []string) bool {
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--config":
			if i+1 < len(args) {
				i++
			}
		case strings.HasPrefix(args[i], "--config=") || args[i] == "--no-color" ||
			args[i] == "-h" || args[i] == "--help" || args[i] == "--version":
		default:
			return true
		}
	}
	return false
}
