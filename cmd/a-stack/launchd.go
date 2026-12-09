package main

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mzmzeee/a-stack/internal/stack"
)

// On macOS, a-stack service keeps the service running with a launchd agent:
// a plist in ~/Library/LaunchAgents that launchctl loads into the user's GUI
// domain. launchd starts it at login and again after a failure. Unlike
// systemd, it cannot skip exit codes 3 and 4, so it tries again every 10
// seconds until the cause is gone.

// launchdLabel is the label of the agent for unit, dev.a-stack by default
// (stack.LaunchdLabel).
func launchdLabel(unit string) string { return "dev." + unit }

func launchdFile(unit, home string) string {
	return filepath.Join(home, "Library", "LaunchAgents", launchdLabel(unit)+".plist")
}

// launchdLog is the file that gets the service's output, such as its ready line.
func launchdLog(label, home string) string {
	return filepath.Join(home, "Library", "Logs", strings.TrimPrefix(label, "dev.")+".log")
}

func launchdDomain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func launchctl(args ...string) (string, error) { return runCommand("launchctl", args...) }

// launchdState is the state that launchctl print shows for a loaded agent,
// such as running, or "" when the agent is not loaded.
func launchdState(label string) string {
	state, _ := launchdPrint(label)
	return state
}

// launchdPrint returns the state and the plist path that launchctl print
// shows for a loaded agent, or "" when the agent is not loaded.
func launchdPrint(label string) (state, path string) {
	out, err := launchctl("print", launchdDomain()+"/"+label)
	if err != nil {
		return "", ""
	}

	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "state = "); ok && state == "" {
			state = v
		} else if v, ok := strings.CutPrefix(line, "path = "); ok && path == "" {
			path = v
		}
	}

	if state == "" {
		state = "loaded"
	}

	return state, path
}

// launchdProgram is the binary in the loaded agent's plist, and whether it
// runs.
func launchdProgram(label string) (binary, state string, running bool) {
	active, path := launchdPrint(label)

	content, err := os.ReadFile(path)
	if err != nil {
		return "", "", false
	}

	binary, state = plistCommand(string(content))
	return binary, state, active == "running"
}

func launchdFailed(step, out string) error {
	return &stack.Error{Code: "integration_unavailable", Message: "launchctl " + step + " failed: " + printable(out), Retryable: true}
}

const plistHead = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
`

// renderPlist is the launchd agent that runs exe serve --state-dir state.
func renderPlist(label, exe, state, log string) (string, error) {
	values := []string{label, exe, state, log}
	// XML has no control characters, U+FFFE or U+FFFF. xml.EscapeText would
	// write U+FFFD for them and for invalid UTF-8, which names another path.
	for i, v := range values {
		if !utf8.ValidString(v) || strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f || r == 0xfffe || r == 0xffff }) {
			return "", invalid("cannot write a path with control characters or invalid UTF-8 into the plist: " + printable(v))
		}

		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(v))
		values[i] = b.String()
	}

	return plistHead + fmt.Sprintf(`	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>serve</string>
		<string>--state-dir</string>
		<string>%s</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>Umask</key>
	<integer>63</integer>
	<key>StandardOutPath</key>
	<string>%[4]s</string>
	<key>StandardErrorPath</key>
	<string>%[4]s</string>
</dict>
</plist>
`, values[0], values[1], values[2], values[3]), nil
}

// plistCommand returns the binary and the --state-dir of a plist's
// ProgramArguments.
func plistCommand(content string) (binary, state string) {
	var plist struct {
		Dict struct {
			Items []struct {
				XMLName xml.Name
				Text    string   `xml:",chardata"`
				Strings []string `xml:"string"`
			} `xml:",any"`
		} `xml:"dict"`
	}
	if xml.Unmarshal([]byte(content), &plist) != nil {
		return "", ""
	}

	items := plist.Dict.Items
	for i, item := range items {
		if item.XMLName.Local == "key" && item.Text == "ProgramArguments" && i+1 < len(items) {
			args := items[i+1].Strings
			for j, a := range args {
				if j == 0 {
					binary = a
				} else if a == "--state-dir" && j+1 < len(args) {
					state = args[j+1]
				}
			}
		}
	}

	return binary, state
}

// launchdCommand runs service install, uninstall or status with launchd.
func launchdCommand(command, label, file, state, home string, data map[string]any) ([]string, error) {
	target, log := launchdDomain()+"/"+label, launchdLog(label, home)
	data["log"] = log
	switch command {
	case "service install":
		return launchdInstall(label, target, file, state, log, data)
	case "service uninstall":
		data["removed"] = false

		_, err := os.Lstat(file)
		loaded := launchdState(label) != ""
		if err != nil && !loaded {
			return []string{label + " is not installed in " + file + "."}, nil
		}

		// An agent stays loaded after its plist is gone, until bootout.
		if loaded {
			if out, err := launchctl("bootout", target); err != nil {
				return nil, launchdFailed("bootout "+target, out)
			}
		}

		done := "Stopped " + label + " and unloaded it from launchd; " + file + " was already gone."
		if err == nil {
			if err := os.Remove(file); err != nil {
				return nil, &stack.Error{Code: "storage_unavailable", Message: "cannot remove " + file + ": " + err.Error()}
			}

			data["removed"] = true
			done = "Stopped " + label + ", unloaded it from launchd and removed " + file + "."
		}

		return []string{done, "The state directory, your data and the log " + log + " stay as they are."}, nil
	}

	return launchdStatus(label, file, state, log, data), nil
}

func launchdInstall(label, target, file, state, log string, data map[string]any) ([]string, error) {
	// A loaded agent that launchd does not run now owns no state directory.
	active := launchdState(label)
	loaded := active != ""

	return installService(managedService{
		manager: "launchd", unit: label, kind: "plist", subject: file, created: "Wrote", running: active == "running", stale: loaded,
		logs:    "launchctl print " + target + " and " + log,
		again:   "It starts again after a failure and when you log in.",
		restart: "launchctl bootout " + target + " && launchctl bootstrap " + launchdDomain() + " " + file,
		render:  func(exe string) (string, error) { return renderPlist(label, exe, state, log) },
		write:   writeServiceFile(file),
		start: func(status string) error {
			undo := func(err error) error {
				if status == "created" {
					os.Remove(file)
				}

				return err
			}
			if loaded {
				// Start it if it stopped; a running agent stays as it is.
				if out, err := launchctl("kickstart", target); err != nil {
					return undo(launchdFailed("kickstart "+target, out))
				}

				return nil
			}

			// enable undoes an earlier launchctl disable, which blocks bootstrap.
			if out, err := launchctl("enable", target); err != nil {
				return undo(launchdFailed("enable "+target, out))
			}

			if out, err := launchctl("bootstrap", launchdDomain(), file); err != nil {
				return undo(launchdFailed("bootstrap "+launchdDomain()+" "+file, out))
			}

			return nil
		},
	}, state, data)
}

func launchdStatus(label, file, state, log string, data map[string]any) []string {
	content, err := os.ReadFile(file)
	installed := err == nil

	active, path := launchdPrint(label)
	data["installed"], data["loaded"] = installed, active != ""
	if active == "" {
		active = "not loaded"
	}

	data["active"] = active
	// The loaded agent can come from another plist, such as one in another
	// home folder; then Active is about that one.
	loaded := ""
	if !installed && path != "" && path != file {
		if content, err = os.ReadFile(path); err == nil {
			loaded = path
		}
	}

	lines := []string{definitionStatus("Plist:", file, loaded, installed, data), statusColumn("Active:", active)}
	if installed || loaded != "" {
		binary, dir := plistCommand(string(content))
		lines = append(lines, commandStatus(binary, dir, state, "plist", data)...)
	}

	lines = append(lines, statusColumn("Log:", log))

	return append(lines, healthLine(state, data))
}
