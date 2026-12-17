//go:build darwin || linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

func launchTerminal(exe, port, token string) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		dir, e := os.MkdirTemp("", "pig-python-terminal-")
		if e != nil {
			return e
		}
		path := filepath.Join(dir, "launch.command")
		content := "#!/bin/sh\nrm -f " + shellQuote(path) + "\nrmdir " + shellQuote(dir) + "\nexec " + shellQuote(exe) + " --shell-runner " + shellQuote(port) + " " + shellQuote(token) + "\n"
		if e = os.WriteFile(path, []byte(content), 0700); e != nil {
			return e
		}
		cmd = exec.Command("open", "-a", "Terminal", path)
	} else {
		terminal, e := exec.LookPath("x-terminal-emulator")
		if e != nil {
			terminal, e = exec.LookPath("xterm")
		}
		if e != nil {
			return fmt.Errorf("no supported visible terminal found (x-terminal-emulator or xterm): %w", e)
		}
		cmd = exec.Command(terminal, "-e", exe, "--shell-runner", port, token)
	}
	if e := cmd.Start(); e != nil {
		return e
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
func shellQuote(s string) string    { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
func attachConsole()                {}
func configureWorker(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
func configureShell(cmd *exec.Cmd)  { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
func killTree(pid int) error {
	if pid <= 0 {
		return fmt.Errorf("invalid PID %s", strconv.Itoa(pid))
	}
	return syscall.Kill(-pid, syscall.SIGKILL)
}
func ownProcess(cmd *exec.Cmd) (func(), error) { return func() { _ = killTree(cmd.Process.Pid) }, nil }
