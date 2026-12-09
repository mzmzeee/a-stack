package main

import (
	"path/filepath"
	"strings"
)

// shellQuote quotes s as one sh word.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// quotePath is shellQuote for a path with forward slashes. On Windows,
// Claude Code runs hook commands in Git Bash, which mangles backslashes;
// a-stack reads C:/folder as C:\folder.
func quotePath(path string) string { return shellQuote(filepath.ToSlash(path)) }
