package mux

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// GuardCodexRex runs once at CLI startup for Codex commands and hooks.
// A shared Codex server can inherit the Rex block that launched it and
// later run tools for entirely different panes. The inherited block may
// still exist, so even a successful "rex whoami" would not establish
// ownership. Leave TERM_PROGRAM intact to avoid falling back to outer tmux.
func GuardCodexRex() {
	if os.Getenv("TERM_PROGRAM") == "rex" && os.Getenv("REX_BLOCK") != "" &&
		!codexRexSafe(os.Getppid(), codexAncestor) {
		os.Unsetenv("REX_BLOCK")
	}
}

// The innermost Codex process owns the tool. In particular a local
// --no-daemon client can itself be nested below an older server.
func codexRexSafe(pid int, inspect func(int) (int, []string, error)) bool {
	for depth := 0; depth < 64 && pid > 1; depth++ {
		parent, args, err := inspect(pid)
		if err != nil || parent <= 0 || parent == pid {
			return false
		}
		if args != nil {
			if len(args) > 0 && args[0] == "--no-daemon" {
				return true
			}
			// Codex can take global options before app-server.
			return !(slices.Contains(args, "app-server") && slices.Contains(args, "--managed-daemon"))
		}
		pid = parent
	}
	// Direct shell use with an explicit thread ID also works outside Codex.
	return pid == 1
}

// Only request arguments for Codex itself. Avoid scanning unrelated
// processes or treating a prompt or shell command mentioning Codex as one.
func codexAncestor(pid int) (int, []string, error) {
	id := strconv.Itoa(pid)
	out, err := exec.Command("/bin/ps", "-ww", "-p", id, "-o", "ppid=,comm=").Output()
	if err != nil {
		return 0, nil, err
	}
	ppid, name, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	parent, err := strconv.Atoi(ppid)
	name = strings.TrimSpace(name)
	if err != nil || name == "" {
		return 0, nil, os.ErrInvalid
	}
	if filepath.Base(name) != "codex" {
		return parent, nil, nil
	}
	// Linux ps renders argv[0] as text even when the executable path
	// contains spaces. Keep the exact argument boundaries from procfs.
	if runtime.GOOS == "linux" {
		raw, err := os.ReadFile("/proc/" + id + "/cmdline")
		if err != nil || len(raw) == 0 {
			return 0, nil, os.ErrInvalid
		}
		argv := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
		return parent, argv[1:], nil
	}
	out, err = exec.Command("/bin/ps", "-ww", "-p", id, "-o", "args=").Output()
	if err != nil {
		return 0, nil, err
	}
	line := strings.TrimSpace(string(out))
	if tail, ok := strings.CutPrefix(line, name+" "); ok {
		return parent, strings.Fields(tail), nil
	}
	// argv[0] may be a symlink or a bare command name.
	argv := strings.Fields(line)
	if len(argv) == 0 {
		return 0, nil, os.ErrInvalid
	}
	return parent, argv[1:], nil
}
