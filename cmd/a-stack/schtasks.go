package main

import (
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/mzmzeee/a-stack/internal/stack"
)

// On Windows, a-stack service keeps the service running with a Task
// Scheduler task for the current user, which needs no administrator. It
// starts at logon, and the task runs it again every minute; while serve
// runs, the new run is skipped (IgnoreNew), so a serve that stopped starts
// again within a minute. It never times out and keeps running on battery.
// serve sees that Windows made a console just for it, closes it and writes
// its output to the log inside the private state directory (see detachConsole).

// taskUser is the account the task runs as. Tests replace it.
var taskUser = func() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}

	return u.Username, nil
}

func schtasks(args ...string) (string, error) { return runCommand("schtasks", args...) }

func schtasksFailed(step, out string) error {
	return &stack.Error{Code: "integration_unavailable", Message: "schtasks " + step + " failed: " + printable(out), Retryable: true}
}

// serviceLog is the file that a serve run by the task writes its output to:
// inside the state directory, %LOCALAPPDATA%\a-stack\service.log by default.
func serviceLog(state string) string { return filepath.Join(state, "service.log") }

// windowsArg quotes s as one argument of a Windows command line.
func windowsArg(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\"") {
		return s
	}

	var b strings.Builder
	b.WriteByte('"')

	slashes := 0
	for _, c := range []byte(s) {
		switch c {
		case '\\':
			slashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, slashes+1))
			slashes = 0
		default:
			slashes = 0
		}

		b.WriteByte(c)
	}

	b.WriteString(strings.Repeat(`\`, slashes))
	b.WriteByte('"')

	return b.String()
}

// unquoteWindowsArg undoes windowsArg.
func unquoteWindowsArg(s string) string {
	inner, ok := strings.CutPrefix(s, `"`)
	if !ok {
		return s
	}

	inner, _ = strings.CutSuffix(inner, `"`)

	var b strings.Builder
	slashes := 0
	for _, c := range []byte(inner) {
		switch c {
		case '\\':
			slashes++
			continue
		case '"':
			b.WriteString(strings.Repeat(`\`, slashes/2))
		default:
			b.WriteString(strings.Repeat(`\`, slashes))
		}

		slashes = 0
		b.WriteByte(c)
	}

	b.WriteString(strings.Repeat(`\`, slashes/2))

	return b.String()
}

const taskTemplate = `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.4" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>a-stack serve: the local a-stack service. Made by a-stack service install.</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>%[1]s</UserId>
      <Repetition>
        <Interval>PT1M</Interval>
        <StopAtDurationEnd>false</StopAtDurationEnd>
      </Repetition>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>%[1]s</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings>
      <StopOnIdleEnd>false</StopOnIdleEnd>
      <RestartOnIdle>false</RestartOnIdle>
    </IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
    <RestartOnFailure>
      <Interval>PT1M</Interval>
      <Count>999</Count>
    </RestartOnFailure>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>%[2]s</Command>
      <Arguments>%[3]s</Arguments>
    </Exec>
  </Actions>
</Task>
`

const (
	taskPowerShell    = `%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe`
	taskEncodedPrefix = "-NoProfile -NonInteractive -WindowStyle Hidden -EncodedCommand "
)

func powershellLiteral(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// Task Scheduler expands %VAR% in both Command and Arguments, even inside
// quotes. Only paths containing % need a wrapper. Base64 hides those paths
// from expansion; Start-Process waits and preserves the service's exit code,
// with a separate hidden console so serve still detaches and writes its log.
func encodedTaskArguments(exe, args string) string {
	script := "$p = Start-Process -FilePath " + powershellLiteral(exe) + " -ArgumentList " + powershellLiteral(args) + " -WindowStyle Hidden -PassThru -Wait -ErrorAction Stop; exit $p.ExitCode"
	return taskEncodedPrefix + base64.StdEncoding.EncodeToString(utf16File(script)[2:])
}

var encodedTaskScript = regexp.MustCompile(`^\$p = Start-Process -FilePath '((?:[^']|'')*)' -ArgumentList '((?:[^']|'')*)' -WindowStyle Hidden -PassThru -Wait -ErrorAction Stop; exit \$p.ExitCode$`)

func decodeTaskArguments(args string) (exe, command string) {
	encoded, ok := strings.CutPrefix(args, taskEncodedPrefix)
	if !ok {
		return "", ""
	}

	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(data)%2 != 0 {
		return "", ""
	}

	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = uint16(data[2*i]) | uint16(data[2*i+1])<<8
	}

	parts := encodedTaskScript.FindStringSubmatch(string(utf16.Decode(units)))
	if parts == nil {
		return "", ""
	}

	return strings.ReplaceAll(parts[1], "''", "'"), strings.ReplaceAll(parts[2], "''", "'")
}

// renderTask is the task that runs exe serve --state-dir state as account.
func renderTask(account, exe, state string) (string, error) {
	for _, v := range []string{account, exe, state} {
		if strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return "", invalid("cannot write a value with control characters into the task: " + printable(v))
		}
	}

	command, args := windowsArg(exe), "serve --state-dir "+windowsArg(state)
	if strings.ContainsAny(exe+state, "%") {
		command, args = taskPowerShell, encodedTaskArguments(exe, args)
	}

	values := []string{account, command, args}
	for i, v := range values {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(v))
		values[i] = b.String()
	}

	return fmt.Sprintf(taskTemplate, values[0], values[1], values[2]), nil
}

// utf16File is text as UTF-16 with a byte order mark, as schtasks /XML
// reads it.
func utf16File(text string) []byte {
	units := utf16.Encode([]rune(strings.ReplaceAll(text, "\n", "\r\n")))
	b := []byte{0xff, 0xfe}
	for _, u := range units {
		b = append(b, byte(u), byte(u>>8))
	}

	return b
}

// taskCommand returns the binary, the --state-dir and whether the task is
// enabled, from a task's XML as schtasks /Query /XML prints it.
func taskCommand(content string) (binary, state string, enabled bool) {
	// The XML declaration names UTF-16, but the text has already been
	// decoded; encoding/xml would refuse it.
	if i := strings.Index(content, "<Task"); i >= 0 {
		content = content[i:]
	}

	var task struct {
		Enabled string `xml:"Settings>Enabled"`
		Exec    struct {
			Command   string
			Arguments string
		} `xml:"Actions>Exec"`
	}
	if xml.Unmarshal([]byte(content), &task) != nil {
		return "", "", false
	}

	binary, args := unquoteWindowsArg(task.Exec.Command), task.Exec.Arguments
	if strings.EqualFold(binary, taskPowerShell) {
		binary, args = decodeTaskArguments(args)
	}

	if rest, ok := strings.CutPrefix(args, "serve --state-dir "); ok {
		state = unquoteWindowsArg(rest)
	}

	v := strings.TrimSpace(task.Enabled) // xs:boolean also allows 0

	return binary, state, v != "false" && v != "0"
}

// queryTask returns the task's XML, or ok false when there is no task.
func queryTask(name string) (content string, ok bool) {
	out, err := schtasks("/Query", "/TN", name, "/XML")
	if strings.Contains(out, "\x00") { // UTF-16, when not written to a console
		units := make([]uint16, 0, len(out)/2)
		for i := 0; i+1 < len(out); i += 2 {
			units = append(units, uint16(out[i])|uint16(out[i+1])<<8)
		}

		out = strings.TrimPrefix(string(utf16.Decode(units)), "\ufeff")
	}

	return out, err == nil && strings.Contains(out, "<Task")
}

// taskRunning uses the numeric Task Scheduler state, not the localized
// status text from schtasks. A stopped installed task must not be started
// by update. It fails when PowerShell is blocked or has no ScheduledTasks.
func taskRunning(name string) (bool, error) {
	out, err := runCommand("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "[int](Get-ScheduledTask -TaskName '"+name+"').State")
	return err == nil && strings.TrimSpace(out) == "4", err
}

// schtasksCommand runs service install, uninstall or status with Task
// Scheduler.
func schtasksCommand(command, name, state string, data map[string]any) ([]string, error) {
	log := serviceLog(state)
	data["log"] = log
	switch command {
	case "service install":
		return schtasksInstall(name, state, log, data)
	case "service uninstall":
		data["removed"] = false

		if _, ok := queryTask(name); !ok {
			return []string{"The task " + name + " is not installed."}, nil
		}

		_, _ = schtasks("/End", "/TN", name) // fails when it does not run
		if out, err := schtasks("/Delete", "/TN", name, "/F"); err != nil {
			return nil, schtasksFailed("/Delete /TN "+name, out)
		}

		data["removed"] = true

		return []string{"Stopped and removed the task " + name + ".", "The state directory, your data and the log " + log + " stay as they are."}, nil
	}

	return schtasksStatus(name, state, log, data), nil
}

func schtasksInstall(name, state, log string, data map[string]any) ([]string, error) {
	// An installed task that does not run now owns no state directory.
	old, installed := queryTask(name)

	running, err := taskRunning(name)
	var notes []string
	if err != nil {
		// Without the task state, a service that answers beside an enabled
		// task counts as the task's, so the owner check cannot lock it out.
		// service stop disables the task, so a disabled task runs nothing.
		_, _, enabled := taskCommand(old)
		_, _, healthErr := health(state)
		if running = installed && enabled && healthErr == nil; running {
			notes = []string{"Cannot read the task state with PowerShell; if a-stack serve runs in a terminal, stop it with Ctrl-C."}
		}
	}

	return installService(managedService{
		manager: "Task Scheduler", unit: "the task " + name, kind: "task", subject: "the Task Scheduler task " + name, created: "Created", running: running, stale: running,
		logs:    "schtasks /Query /TN " + name + " /V /FO LIST and " + log,
		again:   "It starts when you log in, and again within a minute after it stops.",
		restart: restartCommand(name),
		notes:   notes,
		render: func(exe string) (string, error) {
			account, err := taskUser()
			if err != nil {
				return "", &stack.Error{Code: "integration_unavailable", Message: "cannot find the current user"}
			}

			return renderTask(account, exe, state)
		},
		write: func(exe, content string) (string, error) {
			status := "created"
			if installed {
				status = "updated"
				// Replace old direct actions too: they may have the right paths but
				// still expand a literal %VAR% when the task runs.
				safePaths := !strings.ContainsAny(exe+state, "%") || strings.Contains(old, encodedTaskArguments(exe, "serve --state-dir "+windowsArg(state)))
				if binary, dir, enabled := taskCommand(old); binary == exe && dir == state && enabled && safePaths {
					status = "unchanged"
				}
			}

			if status == "unchanged" {
				return status, nil
			}

			return status, createTask(name, content)
		},
		start: func(status string) error {
			if running {
				return nil
			}

			out, err := schtasks("/Run", "/TN", name)
			if err == nil {
				return nil
			}

			if status == "created" {
				_, _ = schtasks("/Delete", "/TN", name, "/F")
			}

			return schtasksFailed("/Run /TN "+name, out)
		},
	}, state, data)
}

// createTask creates or replaces the task name from its XML.
func createTask(name, content string) error {
	f, err := os.CreateTemp("", "a-stack-task-*.xml")
	if err != nil {
		return &stack.Error{Code: "storage_unavailable", Message: "cannot write the task file: " + err.Error()}
	}
	defer os.Remove(f.Name())

	_, err = f.Write(utf16File(content))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		return &stack.Error{Code: "storage_unavailable", Message: "cannot write the task file: " + err.Error()}
	}

	if out, err := schtasks("/Create", "/XML", f.Name(), "/TN", name, "/F"); err != nil {
		return schtasksFailed("/Create /TN "+name, out)
	}

	return nil
}

func schtasksStatus(name, state, log string, data map[string]any) []string {
	content, installed := queryTask(name)
	data["installed"] = installed

	lines := []string{definitionStatus("Task:", name, "", installed, data)}
	if installed {
		binary, dir, enabled := taskCommand(content)
		data["enabled"] = enabled
		lines = append(append(lines, statusColumn("Enabled:", fmt.Sprint(enabled))), commandStatus(binary, dir, state, "task", data)...)
	}

	lines = append(lines, statusColumn("Log:", log))

	return append(lines, healthLine(state, data))
}
