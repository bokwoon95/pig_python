package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

type shellSpec struct {
	ID         string         `json:"shellCommandID"`
	Command    string         `json:"command"`
	Cwd        string         `json:"cwd"`
	Shell      string         `json:"shell"`
	OutputFile string         `json:"outputFile,omitempty"`
	Env        map[string]any `json:"env,omitempty"`
}
type shellEvent struct {
	State    string `json:"state"`
	Token    string `json:"token,omitempty"`
	PID      int    `json:"pid,omitempty"`
	ExitCode *int   `json:"exitCode,omitempty"`
	Error    string `json:"error,omitempty"`
}
type shellCommand struct {
	mu                sync.Mutex
	spec              shellSpec
	owner, state, err string
	exitCode          *int
	pid               int
	conn              net.Conn
	done              chan struct{}
	stopping          bool
	notificationError string
	silent            bool // Internal provisioning is awaited by start; do not send a duplicate follow-up.
}

func (c *shellCommand) infoLocked() map[string]any {
	r := map[string]any{"shellCommandID": c.spec.ID, "command": c.spec.Command, "cwd": c.spec.Cwd, "shell": c.spec.Shell, "state": c.state}
	if c.spec.OutputFile != "" {
		r["outputFile"] = c.spec.OutputFile
	}
	if c.pid != 0 {
		r["pid"] = c.pid
	}
	if c.exitCode != nil {
		r["exitCode"] = *c.exitCode
	}
	if c.err != "" {
		r["error"] = c.err
	}
	if c.notificationError != "" {
		r["notificationError"] = c.notificationError
	}
	return r
}
func (c *shellCommand) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != "running" && c.state != "starting" {
		// A failed command may be finished while its inspection window is open.
		if c.conn != nil {
			_ = c.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
			_ = json.NewEncoder(c.conn).Encode(map[string]string{"action": "close"})
		}
		return
	}
	c.stopping = true
	if c.conn != nil {
		_ = c.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_ = json.NewEncoder(c.conn).Encode(map[string]string{"action": "stop"})
	}
}
func (m *manager) shellHandle(ctx sdk.Context, owner string, a map[string]any) (any, error) {
	switch str(a, "action") {
	case "shell_command_start":
		return m.shellStart(ctx, owner, a)
	case "shell_command_list":
		m.mu.Lock()
		defer m.mu.Unlock()
		out := []map[string]any{}
		for _, c := range m.commands {
			c.mu.Lock()
			if c.owner == owner {
				out = append(out, c.infoLocked())
			}
			c.mu.Unlock()
		}
		sort.Slice(out, func(i, j int) bool {
			return fmt.Sprint(out[i]["shellCommandID"]) < fmt.Sprint(out[j]["shellCommandID"])
		})
		return jsonText(out), nil
	}
	m.mu.Lock()
	c := m.commands[str(a, "shellCommandID")]
	m.mu.Unlock()
	if c == nil || c.owner != owner {
		return nil, errors.New("unknown shellCommandID in this PiG session")
	}
	switch str(a, "action") {
	case "shell_command_stop":
		c.stop()
		waitDone(c.done, ctx.Done(), 5000)
	case "shell_command_status":
	default:
		return nil, errors.New("unknown shell action")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return jsonText(c.infoLocked()), nil
}
func (m *manager) shellStart(ctx sdk.Context, owner string, a map[string]any) (any, error) {
	return m.shellStartTracked(ctx, owner, a, false)
}
func (m *manager) shellStartTracked(ctx sdk.Context, owner string, a map[string]any, silent bool) (any, error) {
	command := str(a, "command")
	if strings.TrimSpace(command) == "" {
		return nil, errors.New("command is required")
	}
	spec := shellSpec{ID: newID(), Command: command, Cwd: str(a, "cwd"), Shell: str(a, "shell"), OutputFile: str(a, "outputFile")}
	spec.Env, _ = a["env"].(map[string]any)
	if spec.Cwd == "" {
		spec.Cwd = ctx.Cwd()
	}
	var e error
	spec.Cwd, e = filepath.Abs(spec.Cwd)
	if e != nil {
		return nil, e
	}
	if spec.Shell == "" {
		spec.Shell = "sh"
		if runtime.GOOS == "windows" {
			spec.Shell = "powershell"
		}
	}
	if spec.OutputFile != "" {
		if !filepath.IsAbs(spec.OutputFile) {
			spec.OutputFile = filepath.Join(spec.Cwd, spec.OutputFile)
		}
		if _, e = os.Lstat(spec.OutputFile); !errors.Is(e, os.ErrNotExist) {
			return nil, errors.New("outputFile already exists or cannot be inspected; choose a new file")
		}
	}
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	defer listener.Close()
	token := randomToken()
	exe, e := os.Executable()
	if e != nil {
		return nil, e
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, errors.New("extension shutting down")
	}
	active := 0
	for _, c := range m.commands {
		c.mu.Lock()
		if c.state == "running" || c.state == "starting" {
			active++
		}
		c.mu.Unlock()
	}
	m.mu.Unlock()
	if active >= 32 {
		return nil, errors.New("32 active shell commands; stop one first")
	}
	// The runner receives command/env over authenticated loopback, not command-line arguments.
	if e = launchTerminal(exe, fmt.Sprint(listener.Addr().(*net.TCPAddr).Port), token); e != nil {
		return nil, e
	}
	_ = listener.(*net.TCPListener).SetDeadline(time.Now().Add(20 * time.Second))
	startupDone := make(chan struct{})
	defer close(startupDone)
	go func() {
		select {
		case <-ctx.Done():
			_ = listener.Close()
		case <-startupDone:
		}
	}()
	var conn net.Conn
	var decoder *json.Decoder
	for {
		conn, e = listener.Accept()
		if e != nil {
			return nil, fmt.Errorf("terminal startup: %w", e)
		}
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		reader := bufio.NewReaderSize(conn, 4096)
		line, err := reader.ReadSlice('\n')
		var hello shellEvent
		if err != nil || json.Unmarshal(line, &hello) != nil || hello.Token != token || hello.State != "ready" {
			conn.Close()
			continue
		}
		_ = conn.SetReadDeadline(time.Time{})
		decoder = json.NewDecoder(reader)
		break
	}
	if e = json.NewEncoder(conn).Encode(spec); e != nil {
		conn.Close()
		return nil, e
	}
	c := &shellCommand{spec: spec, owner: owner, state: "starting", conn: conn, done: make(chan struct{}), silent: silent}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		conn.Close()
		return nil, errors.New("extension shutting down")
	}
	m.commands[spec.ID] = c
	m.wg.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.wg.Done()
		defer conn.Close()
		completed := false
		defer func() {
			if !completed {
				close(c.done)
			}
		}()
		for {
			var event shellEvent
			e := decoder.Decode(&event)
			c.mu.Lock()
			if completed {
				// Keep control of a held window without reporting completion twice.
				if e != nil {
					c.conn = nil
					c.mu.Unlock()
					return
				}
				c.mu.Unlock()
				continue
			}
			if e != nil {
				c.conn = nil
				if c.state == "running" || c.state == "starting" {
					c.state = "terminated"
					c.err = "terminal/control connection closed: " + e.Error()
				}
			} else {
				c.state = event.State
				c.exitCode = event.ExitCode
				c.err = event.Error
				if event.PID != 0 {
					c.pid = event.PID
				}
			}
			terminal := c.state != "running" && c.state != "starting"
			stopping := c.stopping
			if terminal && stopping {
				c.state = "stopped"
			}
			content := "shellCommandID=" + spec.ID + " " + c.state
			if c.exitCode != nil {
				content += fmt.Sprintf(" exitCode=%d", *c.exitCode)
			}
			details := c.infoLocked()
			c.mu.Unlock()
			if terminal {
				// Command completion must not wait for the user to dismiss the terminal.
				completed = true
				close(c.done)
				if !stopping && !c.silent {
					m.notifyDetails(ctx, owner, content, details)
				}
				if e != nil {
					return
				}
			}
		}
	}()
	c.mu.Lock()
	defer c.mu.Unlock()
	return jsonText(c.infoLocked()), nil
}

// runShell lives in its own native terminal. No pipes touch the command's output
// unless outputFile was explicitly requested. Control frames never use stdio.
func runShell(port, token string) (code int) {
	attachConsole()
	conn, e := net.DialTimeout("tcp4", "127.0.0.1:"+port, 10*time.Second)
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		return 1
	}
	defer conn.Close()
	encoder := json.NewEncoder(conn)
	_ = encoder.Encode(shellEvent{State: "ready", Token: token})
	decoder := json.NewDecoder(conn)
	var spec shellSpec
	_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
	if e = decoder.Decode(&spec); e != nil {
		return 1
	}
	_ = conn.SetReadDeadline(time.Time{})
	closeTerminal := make(chan struct{})
	controlDone := make(chan struct{})
	var processMu sync.Mutex
	runningPID := 0
	go func() {
		defer close(controlDone)
		var control map[string]string
		_ = decoder.Decode(&control)
		close(closeTerminal)
		processMu.Lock()
		defer processMu.Unlock()
		if runningPID != 0 {
			_ = killTree(runningPID)
		}
	}()
	defer func() {
		if code != 0 {
			select {
			case <-closeTerminal: // Explicit stop or extension shutdown: do not pause.
			default:
				fmt.Fprintln(os.Stdout, "[pig_python] Command failed. Press Enter to close this window.")
				entered := make(chan struct{})
				go func() {
					_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
					close(entered)
				}()
				select {
				case <-entered:
				case <-closeTerminal:
				}
			}
		}
		_ = conn.Close()
		<-controlDone
	}()
	// shell argv is constructed here, never interpolated into the terminal launcher.
	cmd, cleanup, e := makeShell(spec)
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		_ = encoder.Encode(shellEvent{State: "failed", Error: e.Error()})
		return 1
	}
	defer cleanup()
	cmd.Dir = spec.Cwd
	cmd.Env = mergedEnv(spec.Env, map[string]string{"PYTHONUTF8": "1"})
	cmd.Stdin = os.Stdin
	var log *os.File
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if spec.OutputFile != "" {
		log, e = os.OpenFile(spec.OutputFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			fmt.Fprintln(os.Stderr, e)
			_ = encoder.Encode(shellEvent{State: "failed", Error: e.Error()})
			return 1
		}
		defer log.Close()
		lock := &sync.Mutex{}
		cmd.Stdout = lockedTee{lock, os.Stdout, log}
		cmd.Stderr = lockedTee{lock, os.Stderr, log}
		cmd.WaitDelay = 2 * time.Second
	}
	// Non-interactive shells do not echo their scripts. Show the submitted
	// command ourselves, without exposing the runner's authentication token.
	cwd := cmd.Dir
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	fmt.Fprintf(cmd.Stdout, "[pig_python] shell: %s\n[pig_python] cwd: %s\n[pig_python] command:\n%s\n\n", displayText(spec.Shell), displayText(cwd), displayText(spec.Command))
	started := time.Now()
	showExit := func(code int) {
		fmt.Fprintf(cmd.Stdout, "\n[pig_python] exit %d; elapsed %s\n", code, time.Since(started).Round(time.Millisecond))
	}
	configureShell(cmd)
	if e = cmd.Start(); e != nil {
		fmt.Fprintln(cmd.Stderr, e)
		showExit(1)
		_ = encoder.Encode(shellEvent{State: "failed", Error: e.Error()})
		return 1
	}
	processMu.Lock()
	runningPID = cmd.Process.Pid
	select {
	case <-closeTerminal:
		_ = killTree(runningPID)
	default:
	}
	processMu.Unlock()
	release, e := ownProcess(cmd)
	if e != nil {
		_ = killTree(cmd.Process.Pid)
		_ = cmd.Wait()
		processMu.Lock()
		runningPID = 0
		processMu.Unlock()
		fmt.Fprintln(cmd.Stderr, e)
		showExit(1)
		_ = encoder.Encode(shellEvent{State: "failed", Error: e.Error()})
		return 1
	}
	defer release()
	_ = encoder.Encode(shellEvent{State: "running", PID: cmd.Process.Pid})
	e = cmd.Wait()
	processMu.Lock()
	runningPID = 0
	processMu.Unlock()
	code = 0
	state := "succeeded"
	message := ""
	if e != nil {
		code = 1
		var exit *exec.ExitError
		if errors.As(e, &exit) {
			code = exit.ExitCode()
		}
		state = "failed"
		message = e.Error()
	}
	showExit(code)
	if log != nil {
		_ = log.Sync()
	}
	_ = encoder.Encode(shellEvent{State: state, ExitCode: &code, Error: message})
	return code
}

type lockedTee struct {
	mu           *sync.Mutex
	console, log io.Writer
}

func (w lockedTee) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, e := w.log.Write(p)
	if e != nil {
		return n, e
	}
	_, e = w.console.Write(p)
	return n, e
}
func makeShell(s shellSpec) (*exec.Cmd, func(), error) {
	cleanup := func() {}
	switch s.Shell {
	case "sh", "bash":
		return exec.Command(s.Shell, "-c", s.Command), cleanup, nil
	case "cmd":
		return exec.Command("cmd.exe", "/d", "/s", "/c", s.Command), cleanup, nil
	case "powershell":
		// A file avoids command-line quoting/length limits; propagate native exit codes.
		dir, e := os.MkdirTemp("", "pig-python-shell-")
		if e != nil {
			return nil, cleanup, e
		}
		cleanup = func() { _ = os.RemoveAll(dir) }
		path := filepath.Join(dir, "command.ps1")
		script := "$ErrorActionPreference = 'Stop'\n$global:LASTEXITCODE = 0\ntry {\n" + s.Command + "\nif (-not $?) { exit 1 }\nexit $LASTEXITCODE\n} catch { Write-Error -ErrorRecord $_ -ErrorAction Continue; exit 1 }\n"
		if e = os.WriteFile(path, []byte("\ufeff"+script), 0600); e != nil {
			cleanup()
			return nil, func() {}, e
		}
		return exec.Command("powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", path), cleanup, nil
	default:
		return nil, cleanup, errors.New("unsupported shell")
	}
}
