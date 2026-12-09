package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/mzmzeee/a-stack/contrib/systemd"
	"github.com/mzmzeee/a-stack/internal/stack"
)

// Tests replace these, so that they never run the real systemctl or
// launchctl. serviceOS picks the service manager: launchd on macOS (see
// launchd.go), Task Scheduler on Windows (see schtasks.go), systemd
// otherwise.
var (
	runCommand = func(name string, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	serviceWait = 10 * time.Second
	serviceOS   = runtime.GOOS
	taskName    = stack.WindowsTaskName
)

// defaultExecStart is the command of the embedded unit. install replaces it
// when the binary or the state directory is somewhere else.
const defaultExecStart = "ExecStart=%h/.local/bin/a-stack serve --state-dir %h/.local/state/a-stack\n"

func isServiceCommand(command string) bool {
	return command == "service install" || command == "service uninstall" || command == "service status"
}

func systemctl(args ...string) (string, error) {
	return runCommand("systemctl", append([]string{"--user"}, args...)...)
}

var plainUnit = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// unitName is a-stack, or a per-user task name on Windows. A_STACK_SERVICE_UNIT
// changes it only to test beside a real service; it is not documented.
func unitName() (string, error) {
	name := os.Getenv("A_STACK_SERVICE_UNIT")
	if name == "" {
		if serviceOS == "windows" {
			return taskName()
		}

		return "a-stack", nil
	}

	if !plainUnit.MatchString(name) {
		return "", invalid("A_STACK_SERVICE_UNIT must be a plain unit name")
	}

	return name, nil
}

// unitFile is the user unit path, below XDG_CONFIG_HOME or ~/.config.
func unitFile(unit, home string) (string, error) {
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		config = filepath.Join(home, ".config")
	} else if !filepath.IsAbs(config) {
		return "", invalid("XDG_CONFIG_HOME must be absolute")
	}

	return filepath.Join(config, "systemd", "user", unit+".service"), nil
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9/._+@-]+$`)

// unitWord writes path as one word of an ExecStart line: %h/rel when it is
// that path in the home folder, else quoted when it has other characters.
// systemd reads % as a specifier, so it is doubled. It reads $ as a variable
// only in the arguments, not in the executable path.
func unitWord(path, home, rel string, executable bool) (string, error) {
	if home != "" && path == filepath.Join(home, rel) {
		return "%h/" + rel, nil
	}

	if strings.ContainsFunc(path, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", invalid("cannot write a path with control characters into the unit: " + printable(path))
	}

	word := strings.ReplaceAll(path, "%", "%%")
	if !executable {
		word = strings.ReplaceAll(word, "$", "$$")
	}

	if plainWord.MatchString(path) {
		return word, nil
	}

	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(word) + `"`, nil
}

// unitWords splits an ExecStart command as unitWord writes it.
func unitWords(line, home string) []string {
	var words []string

	var b strings.Builder
	inWord, quoted := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		next := byte(0)
		if i+1 < len(line) {
			next = line[i+1]
		}

		switch {
		case c == ' ' && !quoted:
			if inWord {
				words = append(words, b.String())
				b.Reset()
			}

			inWord = false
			continue
		case c == '"':
			quoted = !quoted
		case c == '\\' && next != 0, (c == '%' || (c == '$' && len(words) > 0)) && next == c:
			b.WriteByte(next)
			i++
		case c == '%' && next == 'h':
			b.WriteString(home)
			i++
		default:
			b.WriteByte(c)
		}

		inWord = true
	}

	if inWord {
		words = append(words, b.String())
	}

	return words
}

// renderUnit is the embedded unit with a command for this binary and state
// directory.
func renderUnit(exe, state, home string) (string, error) {
	binary, err := unitWord(exe, home, ".local/bin/a-stack", true)
	if err != nil {
		return "", err
	}

	dir, err := unitWord(state, home, ".local/state/a-stack", false)
	if err != nil {
		return "", err
	}

	return strings.Replace(systemd.Unit, defaultExecStart, "ExecStart="+binary+" serve --state-dir "+dir+"\n", 1), nil
}

// unitCommand returns the binary and the --state-dir of a unit's ExecStart.
func unitCommand(unit, home string) (binary, state string) {
	for _, line := range strings.Split(unit, "\n") {
		if rest, ok := strings.CutPrefix(line, "ExecStart="); ok {
			binary, state = "", ""
			words := unitWords(rest, home)
			for i, w := range words {
				if i == 0 {
					binary = w
				} else if w == "--state-dir" && i+1 < len(words) {
					state = words[i+1]
				}
			}
		}
	}

	return binary, state
}

// health asks the service of state, like a-stack health.
func health(state string) (stack.Health, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return healthContext(ctx, state)
}

func healthContext(ctx context.Context, state string) (stack.Health, string, error) {
	var h stack.Health
	client, err := stack.NewClient(state, "", stack.OperatorCapability)
	if err != nil {
		return h, "", err
	}

	data, err := client.Do(ctx, "GET", "/v1/health", nil)
	if err != nil {
		return h, "", err
	}

	var envelope struct {
		Data stack.Health `json:"data"`
	}
	if json.Unmarshal(data, &envelope) != nil {
		return h, "", &stack.Error{Code: "storage_unavailable", Message: "invalid service response", Retryable: true}
	}

	return envelope.Data, client.Discovery.URL, nil
}

// linger reports loginctl's Linger setting: yes, no or unknown.
func linger() (value, name string) {
	u, err := user.Current()
	if err != nil {
		return "unknown", ""
	}

	out, err := runCommand("loginctl", "show-user", u.Username, "-p", "Linger")
	if v, ok := strings.CutPrefix(out, "Linger="); err == nil && ok {
		return v, u.Username
	}

	return "unknown", u.Username
}

func lingerHint(name string) string {
	return "To start a-stack at boot, before you log in, run: loginctl enable-linger " + name
}

func systemdFailed(step, out string) error {
	return &stack.Error{Code: "integration_unavailable", Message: "systemctl --user " + step + " failed: " + printable(out), Retryable: true}
}

// serviceCommand runs service install, uninstall or status. It needs no
// credential. install records the requested sharing setting in the state directory.
func serviceCommand(command, state string, machine bool, stdout io.Writer, sharing ...bool) error {
	unit, err := unitName()
	if err != nil {
		return err
	}

	restart := restartCommand(unit)

	home, err := os.UserHomeDir()
	if err != nil {
		return invalid("cannot find home directory")
	}

	var file string
	switch serviceOS {
	case "darwin":
		unit, file = stack.LaunchdLabel(unit), launchdFile(unit, home)
	case "windows": // a task has no file of its own
	default:
		if file, err = unitFile(unit, home); err != nil {
			return err
		}
	}

	data := map[string]any{"unit": unit}
	if command == "service install" && len(sharing) > 0 {
		data["share"] = sharing[0]
	}

	if file != "" {
		data["unit_file"] = file
	}

	wasRunning := false
	if enabled, _ := data["share"].(bool); enabled {
		_, _, err := health(state)
		wasRunning = err == nil
	}

	var lines []string
	switch {
	case serviceOS == "windows":
		lines, err = schtasksCommand(command, unit, state, data)
	case serviceOS == "darwin":
		lines, err = launchdCommand(command, unit, file, state, home, data)
	case command == "service install":
		lines, err = serviceInstall(unit, file, state, home, data)
	case command == "service uninstall":
		lines, err = serviceUninstall(unit, file, data)
	default:
		lines = serviceStatus(unit, file, state, home, data)
	}

	if err != nil {
		return err
	}

	if enabled, _ := data["share"].(bool); enabled {
		deadline := time.Now().Add(serviceWait)
		for {
			h, _, healthErr := health(state)

			if wasRunning {
				// Its old Host setting can survive removal of the proxy rule. A restart
				// rechecks ownership and applies the desired configuration together.
				hint := "Restart the running service to apply sharing: " + restart
				data["restart_hint"] = hint
				lines = append(lines, hint)
				break
			}

			if healthErr == nil && h.SharedURL != "" {
				data["shared_url"] = h.SharedURL
				lines = append(lines, "Shared at "+h.SharedURL)
				break
			}

			if time.Now().After(deadline) {
				return &stack.Error{Code: "integration_unavailable", Message: "service has not configured Tailscale Serve; check its log for Tailscale sign-in, HTTPS and port errors", Retryable: true}
			}

			time.Sleep(100 * time.Millisecond)
		}
	}

	if machine {
		return json.NewEncoder(stdout).Encode(map[string]any{"data": data})
	}

	_, err = io.WriteString(stdout, strings.Join(lines, "\n")+"\n")

	return err
}

// serviceBinary is the real path of the running a-stack binary.
func serviceBinary() (string, error) {
	exe, err := executable()
	if err == nil {
		original := exe
		exe, err = stack.ResolvePath(exe)
		if err == nil && serviceOS == "windows" && packageUpdate(original) == "scoop update a-stack" {
			exe = original
		}
	}

	if err != nil {
		return "", &stack.Error{Code: "integration_unavailable", Message: "cannot find the running a-stack binary"}
	}

	return exe, nil
}

// managedService is what service install needs from systemd, launchd or
// Task Scheduler; installService runs the steps they share.
type managedService struct {
	manager string   // systemd, launchd or Task Scheduler
	unit    string   // the unit, agent or task, as errors name it
	kind    string   // unit, plist or task
	subject string   // the file, or the task, that install writes
	created string   // the verb for a new definition: Wrote or Created
	logs    string   // where to look when the service does not answer
	again   string   // when the manager starts the service again
	restart string   // the command that applies a changed definition
	running bool     // the manager runs a serve now
	stale   bool     // a running service keeps an older definition until restarted
	notes   []string // lines after the command
	render  func(exe string) (string, error)
	// write installs the definition and returns created, updated or unchanged.
	write func(exe, content string) (status string, err error)
	// start runs the service unless it runs. When the manager does not take
	// a new definition, start removes it again, so that the failed install
	// leaves nothing behind.
	start func(status string) error
}

func installService(m managedService, state string, data map[string]any) ([]string, error) {
	exe, err := serviceBinary()
	if err != nil {
		return nil, err
	}

	content, err := m.render(exe)
	if err != nil {
		return nil, err
	}

	// Only one service can own a state directory. A serve that the manager
	// does not run would make the managed one fail with exit code 3, so it
	// must stop first.
	if !m.running {
		if _, _, err := health(state); err == nil {
			return nil, &stack.Error{Code: "conflict", Message: "a-stack serve already runs for " + state + " outside " + m.manager + "; press Ctrl-C in its terminal first, then run a-stack service install again"}
		}
	}

	if err := configureServiceShare(state, data); err != nil {
		return nil, err
	}

	status, err := m.write(exe, content)
	if err != nil {
		return nil, err
	}

	if err := m.start(status); err != nil {
		return nil, err
	}

	data["unit_file_status"], data["binary"], data["state_dir"] = status, exe, state
	line := map[string]string{"created": m.created, "updated": "Updated", "unchanged": "Kept"}[status] + " " + m.subject + map[string]string{"created": ".", "updated": "; it differed from the " + m.kind + " of this a-stack.", "unchanged": "; it is up to date."}[status]
	lines := append([]string{line, "It runs " + exe + " serve --state-dir " + state + "."}, m.notes...)

	url, err := waitForService(state)
	if err != nil {
		return nil, &stack.Error{Code: "integration_unavailable", Message: m.manager + " started " + m.unit + ", but the service does not answer; see " + m.logs, Retryable: true}
	}

	data["url"] = url
	lines = append(lines, m.manager+" runs a-stack at "+url+". "+m.again)
	if status == "updated" && m.stale {
		hint := "The running service still uses the old " + m.kind + ". To use the new one, run: " + m.restart
		data["restart_hint"] = hint
		lines = append(lines, hint)
	}

	return lines, nil
}

// writeServiceFile is the write step of a definition in file.
func writeServiceFile(file string) func(exe, content string) (string, error) {
	return func(_, content string) (string, error) {
		old, err := os.ReadFile(file)
		status := "unchanged"
		if os.IsNotExist(err) {
			status = "created"
		} else if err != nil {
			return "", &stack.Error{Code: "storage_unavailable", Message: "cannot read " + file}
		} else if string(old) != content {
			status = "updated"
		}

		if status != "unchanged" {
			if err = writeFileAtomic(file, content); err != nil {
				return "", &stack.Error{Code: "storage_unavailable", Message: "cannot write " + file + ": " + err.Error()}
			}
		}

		return status, nil
	}
}

// waitForService waits until the service of state answers, and returns its URL.
func waitForService(state string) (url string, err error) {
	for deadline := time.Now().Add(serviceWait); ; time.Sleep(200 * time.Millisecond) {
		if _, url, err = health(state); err == nil || time.Now().After(deadline) {
			return url, err
		}
	}
}

func serviceInstall(unit, file, state, home string, data map[string]any) ([]string, error) {
	_, err := systemctl("is-active", "--quiet", unit)
	m := managedService{
		manager: "systemd", unit: unit + ".service", kind: "unit", subject: file, created: "Wrote", running: err == nil, stale: err == nil,
		logs:    "systemctl --user status " + unit + " and journalctl --user -u " + unit,
		again:   "It starts again after a crash and when you log in.",
		restart: restartCommand(unit),
		render:  func(exe string) (string, error) { return renderUnit(exe, state, home) },
		write:   writeServiceFile(file),
		start: func(status string) error {
			undo := func(err error) error {
				if status == "created" {
					_, _ = systemctl("disable", unit)
					os.Remove(file)
					_, _ = systemctl("daemon-reload")
				}

				return err
			}
			if out, err := systemctl("daemon-reload"); err != nil {
				return undo(systemdFailed("daemon-reload", out))
			}

			if out, err := systemctl("enable", "--now", unit); err != nil {
				return undo(systemdFailed("enable --now "+unit, out))
			}

			return nil
		},
	}
	if _, err := os.Stat(file + ".d"); err == nil {
		m.notes = []string{"The drop-ins in " + file + ".d also apply; check that they do not change ExecStart."}
	}

	lines, err := installService(m, state, data)
	if err != nil {
		return nil, err
	}

	value, name := linger()
	data["linger"] = value
	if value == "no" {
		lines = append(lines, lingerHint(name))
	}

	return lines, nil
}

// writeFileAtomic writes a 0644 file through a temporary file and a rename.
func writeFileAtomic(file, content string) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(file)+"-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())

	_, err = tmp.WriteString(content)
	if err == nil {
		err = tmp.Chmod(0o644)
	}

	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		return err
	}

	return stack.Rename(tmp.Name(), file)
}

func serviceUninstall(unit, file string, data map[string]any) ([]string, error) {
	data["removed"] = false

	if _, err := os.Lstat(file); err != nil {
		return []string{unit + ".service is not installed in " + file + "."}, nil
	}

	if out, err := systemctl("disable", "--now", unit); err != nil {
		return nil, systemdFailed("disable --now "+unit, out)
	}

	if err := os.Remove(file); err != nil {
		return nil, &stack.Error{Code: "storage_unavailable", Message: "cannot remove " + file + ": " + err.Error()}
	}

	if out, err := systemctl("daemon-reload"); err != nil {
		return nil, systemdFailed("daemon-reload", out)
	}

	data["removed"] = true

	return []string{"Stopped and disabled " + unit + ".service and removed " + file + ".", "The state directory and your data stay as they are."}, nil
}

// systemdUnitFile is the file that systemd loaded the unit from, or "".
func systemdUnitFile(unit string) string {
	path, err := systemctl("show", "-p", "FragmentPath", "--value", unit)
	if err != nil {
		return ""
	}

	return path
}

// serviceProgram is the binary that the service manager runs as the a-stack
// service, from the unit, plist or task it loaded, and whether it runs now.
func serviceProgram() (binary, state string, running bool) {
	unit, err := unitName()
	if err != nil {
		return "", "", false
	}

	switch serviceOS {
	case "darwin":
		return launchdProgram(stack.LaunchdLabel(unit))
	case "windows":
		content, ok := queryTask(unit)
		binary, state, _ = taskCommand(content)
		running, _ := taskRunning(unit)
		return binary, state, ok && running
	}

	home, err := os.UserHomeDir()
	content, readErr := os.ReadFile(systemdUnitFile(unit))
	if err != nil || readErr != nil {
		return "", "", false
	}

	// cat includes drop-ins, whose last ExecStart overrides the main unit.
	if loaded, err := systemctl("cat", unit); err == nil && loaded != "" {
		content = []byte(loaded)
	}

	binary, state = unitCommand(string(content), home)
	_, err = systemctl("is-active", "--quiet", unit)

	return binary, state, err == nil
}

func serviceStatus(unit, file, state, home string, data map[string]any) []string {
	content, err := os.ReadFile(file)
	installed := err == nil
	// systemd can load the unit from elsewhere, such as from a package in
	// /usr/lib/systemd/user; then Enabled and Active are about that one.
	loaded := ""
	if !installed {
		if path := systemdUnitFile(unit); path != "" && path != file {
			if content, err = os.ReadFile(path); err == nil {
				loaded = path
			}
		}
	}

	enabled, _ := systemctl("is-enabled", unit)
	active, _ := systemctl("is-active", unit)
	value, name := linger()
	data["installed"], data["enabled"], data["active"], data["linger"] = installed, enabled, active, value

	lines := []string{definitionStatus("Unit file:", file, loaded, installed, data), statusColumn("Enabled:", enabled), statusColumn("Active:", active)}
	if installed || loaded != "" {
		binary, dir := unitCommand(string(content), home)

		lines = append(lines, commandStatus(binary, dir, state, "unit", data)...)
		if _, err := os.Stat(file + ".d"); err == nil {
			data["drop_ins"] = file + ".d"
			lines = append(lines, statusColumn("Drop-ins:", file+".d"))
		}
	}

	if value == "no" {
		value += "; " + lingerHint(name)
	}

	lines = append(lines, statusColumn("Linger:", value))

	return append(lines, healthLine(state, data))
}

// statusColumn is one line of service status.
func statusColumn(label, text string) string { return fmt.Sprintf("%-11s%s", label, text) }

// definitionStatus is the first line of service status: the unit file, plist
// or task that install writes, or another one that the manager loaded.
func definitionStatus(label, path, loaded string, installed bool, data map[string]any) string {
	switch {
	case loaded != "":
		data["loaded_unit_file"] = loaded
		return statusColumn(label, loaded+" (a-stack service install would write "+path+")")
	case !installed:
		return statusColumn(label, "not installed; run a-stack service install")
	}

	return statusColumn(label, path)
}

// commandStatus is the binary and the state directory that the manager runs.
func commandStatus(binary, dir, state, kind string, data map[string]any) []string {
	data["binary"], data["state_dir"] = binary, dir
	if _, err := os.Stat(binary); err != nil {
		binary += " (missing)"
	}

	lines := []string{statusColumn("Binary:", binary), statusColumn("State dir:", dir)}
	if dir != state {
		lines = append(lines, statusColumn("", "The CLI uses "+state+"; run a-stack service install to use it in the "+kind+" too."))
	}

	return lines
}

// healthLine is the status line of a-stack health for state.
func healthLine(state string, data map[string]any) string {
	h, url, err := health(state)
	if err != nil {
		e, ok := err.(*stack.Error)
		if !ok {
			e = &stack.Error{Code: "storage_unavailable", Message: err.Error()}
		}

		data["health"] = map[string]any{"error": e}
		return statusColumn("Health:", e.Message)
	}

	data["health"] = map[string]any{"data": h, "url": url}

	return statusColumn("Health:", "a-stack "+h.Version+" answers at "+url)
}
