package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/mzmzeee/a-stack/internal/stack"
)

type shareHook struct {
	File, Harness, Command string
	Identity               hookIdentity
}

func shareHookInventory(worktrees []string) ([]shareHook, error) {
	files := map[string]string{}
	for _, harness := range harnesses {
		settings, err := hookSettings(harnessFlags(harness), false)
		if err != nil {
			return nil, err
		}

		for harness, file := range settings {
			files[file] = harness
		}
	}

	for _, tree := range worktrees {
		for _, harness := range harnesses {
			if file, ok := projectHookSettings(tree, harness); ok {
				files[file] = harness
			}
		}
	}

	result := []shareHook{}
	for file, harness := range files {
		commands, err := installedHookCommands(file)
		if err != nil {
			return nil, err
		}

		for _, command := range commands {
			identity, ok := installedHookIdentity(command, harness)
			if ok {
				result = append(result, shareHook{file, harness, command, identity})
			}
		}
	}

	return result, nil
}

func prepareShareAgents(ctx context.Context, state string, source, dest *stack.Client, bundle stack.TransferBundle, manifest string) (map[string]shareAgent, error) {
	ref := stack.Context{WorkspaceID: bundle.Session.WorkspaceID, SessionID: bundle.Session.ID}

	agents, err := listPages[stack.Agent](ctx, source, "/v1/agent/list", ref)
	if err != nil {
		return nil, err
	}

	if len(agents) == 0 {
		return map[string]shareAgent{}, nil
	}

	paths := map[string]string{}
	if manifest != "" {
		data, e := os.ReadFile(manifest)
		if e != nil {
			return nil, e
		}

		if len(data) > 1<<20 || json.Unmarshal(data, &paths) != nil {
			return nil, invalid("--agent-files must be a JSON object mapping Agent IDs to private credential paths")
		}
	}

	trees := []string{}
	for _, agent := range agents {
		if !stack.ValidID(agent.ID) || !orchestratorName.MatchString(agent.Name) {
			return nil, invalid("source returned an invalid Agent ID or name")
		}

		trees = append(trees, agent.WorktreePath)
	}

	hooks, err := shareHookInventory(trees)
	if err != nil {
		return nil, err
	}

	for _, hook := range hooks {
		if paths[hook.Identity.agent] == "" {
			paths[hook.Identity.agent] = hook.Identity.credential
		}
	}

	result := map[string]shareAgent{}
	for _, agent := range agents {
		candidates := []string{paths[agent.ID], filepath.Join(filepath.Dir(state), "a-stack-agents", ref.SessionID, agent.Name+".json"), filepath.Join(filepath.Dir(state), "a-stack-agents", agent.Name+".json")}
		for _, base := range append([]string(nil), candidates...) {
			if base != "" {
				matches, _ := filepath.Glob(base + ".*.json")
				candidates = append(candidates, matches...)
			}
		}

		old := ""
		var profileError error
		for _, path := range candidates {
			if path == "" {
				continue
			}

			credential, e := stack.ReadCredential(path)
			if e != nil || credential.Kind != stack.AgentCapability || credential.Enrollment == nil || credential.Enrollment.DatabaseID != source.Discovery.DatabaseID || (credential.Remote == "") != (source.RemoteName == "") {
				continue
			}

			var own *stack.Client
			if credential.Remote != "" {
				own, e = sharingRemoteClient(ctx, credential.Remote, path, stack.AgentCapability)
				if e != nil {
					if _, profileErr := stack.ReadRemote(credential.Remote); profileErr != nil {
						profileError = invalid("cannot read credential profile " + credential.Remote + " for Agent " + agent.Name + "; check its permissions and contents, or if missing verify the source server and run: a-stack connect " + credential.Remote + " " + source.Discovery.URL)
					}
				}
			} else {
				own, e = stack.NewClientContext(ctx, state, path, stack.AgentCapability)
			}

			if e != nil || own.Discovery.DatabaseID != source.Discovery.DatabaseID || own.Discovery.URL != source.Discovery.URL {
				continue
			}

			session, e := inspectSession(ctx, own, ref)
			if e == nil && session.YourAgentID == agent.ID {
				old = path
				break
			}
		}

		if old == "" {
			if profileError != nil {
				return nil, profileError
			}

			return nil, invalid("cannot locate the private credential for Agent " + agent.Name + "; give --agent-files with its explicit path before sharing")
		}

		newPath := old + "." + bundle.TransferID + ".json"
		request := stack.AgentRegisterRequest{Context: ref, OperationID: bundle.TransferID, Name: agent.Name, WorktreePath: agent.WorktreePath}

		hash, e := stack.PrepareAgentCredential(newPath, dest.Discovery.DatabaseID, "session transfer", bundle.TransferID, request)
		if e != nil {
			return nil, e
		}

		result[agent.ID] = shareAgent{Old: old, New: newPath, Hash: hash}
	}

	return result, nil
}

func migrateShareHooks(agents map[string]shareAgent, source, dest stack.Context) error {
	trees := []string{}
	for id := range agents {
		file, err := enrollmentFile(id)
		if err != nil {
			return err
		}

		if data, e := os.ReadFile(file); e == nil {
			var enrollment hookEnrollment
			if json.Unmarshal(data, &enrollment) == nil {
				trees = append(trees, enrollment.Worktree)
			}
		}
	}

	hooks, err := shareHookInventory(trees)
	if err != nil {
		return err
	}

	// Two paths can lead to one settings file, such as two links or two
	// spellings of a folder, so the hooks are grouped by the file itself:
	// one rewrite repoints them all, and a second would find nothing left.
	type settingsFile struct {
		name, target string
		info         os.FileInfo
		replaced     map[string]string
	}

	var files []*settingsFile
	for _, hook := range hooks {
		agent, ok := agents[hook.Identity.agent]
		if !ok || hook.Identity.credential != agent.Old || !strings.Contains(hook.Command, " --session "+source.SessionID) {
			continue
		}

		// hook install writes through a linked settings file, so this follows it too.
		target := hook.File
		if resolved, err := stack.ResolvePath(hook.File); err == nil {
			target = resolved
		}

		info, statErr := os.Stat(target)

		var file *settingsFile
		for _, f := range files {
			if f.target == target || statErr == nil && f.info != nil && os.SameFile(f.info, info) {
				file = f
				break
			}
		}

		if file == nil {
			file = &settingsFile{name: hook.File, target: target, info: info, replaced: map[string]string{}}
			files = append(files, file)
		}

		command := strings.Replace(hook.Command, "--credential-file "+quotePath(agent.Old), "--credential-file "+quotePath(agent.New), 1)
		file.replaced[hook.Command] = strings.Replace(command, "--workspace "+source.WorkspaceID, "--workspace "+dest.WorkspaceID, 1)
	}

	for _, file := range files {
		changed, err := rewriteHookCommands(file.target, func(command string) (string, error) { return file.replaced[command], nil })
		if err != nil {
			return err
		}

		// The file held hooks to repoint, so no change means it was left alone
		// or changed since; a rerun reads it again.
		if !changed {
			return invalid("cannot repoint the a-stack hooks in " + printable(file.name) + "; check the file, or run hook install there again")
		}
	}

	// Enrollment stays tied to its old credential. Imported Agents must bind or
	// enroll afresh; changing a hook's credential path is not enrollment.

	return nil
}
