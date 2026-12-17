package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

type execution struct {
	id, state, stdout, stderr, exception, traceback string
	outOffset, errOffset                            int64
	done                                            chan struct{}
	notify                                          bool
}
type session struct {
	mu                     sync.Mutex
	id, owner, dir, python string
	cmd                    *exec.Cmd
	conn                   net.Conn
	stdin                  io.WriteCloser
	exec                   *execution
	exited                 bool
	stopping               bool
	ended                  chan struct{}
}

func (s *session) infoLocked() map[string]any {
	state := "idle"
	if s.exec != nil {
		state = s.exec.state
	}
	if s.exited {
		state = "exited"
	}
	return map[string]any{"sessionID": s.id, "state": state, "python": s.python, "artifactDir": s.dir}
}
func randomToken() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func mergedEnv(extra map[string]any, reserved map[string]string) []string {
	values := map[string]string{}
	key := func(k string) string {
		if runtime.GOOS == "windows" {
			return strings.ToUpper(k)
		}
		return k
	}
	for _, entry := range os.Environ() {
		k, v, ok := strings.Cut(entry, "=")
		if ok {
			values[key(k)] = v
		}
	}
	for k, v := range extra {
		if text, ok := v.(string); ok {
			values[key(k)] = text
		}
	}
	for k, v := range reserved {
		values[key(k)] = v
	}
	result := []string{}
	for k, v := range values {
		result = append(result, k+"="+v)
	}
	return result
}
func (m *manager) start(ctx sdk.Context, owner string, a map[string]any) (any, error) {
	workerPath := filepath.Join(m.bundleDir, "src", "worker.py")
	if info, err := os.Stat(workerPath); err != nil || info.IsDir() {
		return nil, fmt.Errorf("missing Python worker at %s; distribute the whole extension folder, not just its executable", workerPath)
	}
	python := str(a, "python")
	if python == "" {
		if e := m.ensureDefaultPython(ctx, owner); e != nil {
			return nil, e
		}
		python = m.python()
	}
	python, e := filepath.Abs(python)
	if e != nil {
		return nil, e
	}
	if _, e = os.Stat(python); e != nil {
		return nil, fmt.Errorf("explicit Python unavailable at %s: %w", python, e)
	}
	if str(a, "python") != "" {
		ready, err := systemCertificatesReady(python)
		if err != nil {
			return nil, err
		}
		if !ready {
			return nil, fmt.Errorf("explicit interpreter %s needs pip-system-certs; install it in that environment with uv --system-certs pip install --python <interpreter> pip-system-certs, then retry; explicit environments are not modified automatically", python)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errors.New("extension shutting down")
	}
	if len(m.sessions) >= 16 {
		return nil, errors.New("session limit 16; stop a session first")
	}
	sid := newID()
	dir := filepath.Join(m.root, "sessions", sid)
	paths := map[string]string{"RUNTIME_DIR": m.root, "SESSION_DIR": dir, "SCREENSHOTS_DIR": filepath.Join(dir, "screenshots"), "DOWNLOADS_DIR": filepath.Join(dir, "downloads"), "CHROME_PROFILE_DIR": filepath.Join(m.root, "profiles", "chrome"), "CAMOUCAT_PROFILE_DIR": filepath.Join(m.root, "profiles", "camoucat"), "INVISIBLE_PLAYWRIGHT_PROFILE_DIR": filepath.Join(m.root, "profiles", "invisible-playwright")}
	for _, p := range paths {
		if e = os.MkdirAll(p, 0700); e != nil {
			return nil, e
		}
	}
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	defer listener.Close()
	token := randomToken()
	s := &session{id: sid, owner: owner, dir: dir, python: python, ended: make(chan struct{})}
	s.cmd = exec.Command(python, "-u", workerPath, fmt.Sprint(listener.Addr().(*net.TCPAddr).Port), token)
	s.cmd.Dir = str(a, "cwd")
	if s.cmd.Dir == "" {
		s.cmd.Dir = ctx.Cwd()
	}
	reserved := map[string]string{"PYTHONUTF8": "1", "PYTHONIOENCODING": "utf-8"}
	for k, v := range paths {
		reserved["PIG_PYTHON_"+k] = v
	}
	extra, _ := a["env"].(map[string]any)
	s.cmd.Env = mergedEnv(extra, reserved)
	out, e := os.OpenFile(filepath.Join(dir, "startup.stdout.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return nil, e
	}
	defer out.Close()
	errout, e := os.OpenFile(filepath.Join(dir, "startup.stderr.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return nil, e
	}
	defer errout.Close()
	s.cmd.Stdout = out
	s.cmd.Stderr = errout
	s.stdin, e = s.cmd.StdinPipe()
	if e != nil {
		return nil, e
	}
	configureWorker(s.cmd)
	if e = s.cmd.Start(); e != nil {
		return nil, e
	}
	release, e := ownProcess(s.cmd)
	if e != nil {
		_ = killTree(s.cmd.Process.Pid)
		_ = s.cmd.Wait()
		return nil, e
	}
	ready := false
	defer func() {
		if !ready {
			s.stop()
		}
	}()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		_ = s.cmd.Wait()
		release()
		s.mu.Lock()
		s.exited = true
		if s.conn != nil {
			_ = s.conn.Close()
		}
		if x := s.exec; x != nil && x.state == "running" {
			x.state = "terminated"
			close(x.done)
		}
		s.mu.Unlock()
		close(s.ended)
		_ = listener.Close()
	}()
	// Startup cancellation closes only this listener; failure cleanup stops the worker.
	startupDone := make(chan struct{})
	defer close(startupDone)
	go func() {
		select {
		case <-ctx.Done():
			_ = listener.Close()
		case <-startupDone:
		}
	}()
	_ = listener.(*net.TCPListener).SetDeadline(time.Now().Add(30 * time.Second))
	for {
		conn, e := listener.Accept()
		if e != nil {
			return nil, fmt.Errorf("Python startup: %w; logs: %s", e, dir)
		}
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		reader := bufio.NewReaderSize(conn, 4096)
		line, e := reader.ReadSlice('\n')
		var hello struct{ Event, Token string }
		if e != nil || json.Unmarshal(line, &hello) != nil || hello.Event != "ready" || hello.Token != token {
			_ = conn.Close()
			continue
		}
		_ = conn.SetReadDeadline(time.Time{})
		s.mu.Lock()
		if s.exited {
			s.mu.Unlock()
			_ = conn.Close()
			return nil, errors.New("worker exited at startup")
		}
		s.conn = conn
		s.mu.Unlock()
		m.wg.Add(1)
		go func() { defer m.wg.Done(); s.protocol(reader) }()
		break
	}
	m.sessions[sid] = s
	ready = true
	result := map[string]any{"sessionID": sid, "state": "idle", "python": python, "paths": paths}
	if uv, _ := findUV(m.root); uv != "" {
		result["uv"] = uv
	}
	return jsonText(result), nil
}
func (s *session) protocol(reader *bufio.Reader) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 8<<20)
	for scanner.Scan() {
		var event struct {
			Event, ExecutionID string
			Exception          *struct{ Type, Message, Traceback string }
		}
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			break
		}
		if event.Event != "done" {
			continue
		}
		s.mu.Lock()
		x := s.exec
		if x != nil && x.id == event.ExecutionID && x.state == "running" {
			x.state = "completed"
			if event.Exception != nil {
				x.state = "failed"
				x.exception = event.Exception.Type + ": " + event.Exception.Message
				x.traceback = filepath.Join(s.dir, x.id+".traceback.txt")
				if e := os.WriteFile(x.traceback, []byte(event.Exception.Traceback), 0600); e != nil {
					x.exception += "; traceback write failed: " + e.Error()
				}
			}
			close(x.done)
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	alive := !s.exited
	s.mu.Unlock()
	if alive {
		_ = killTree(s.cmd.Process.Pid)
	}
}
func (s *session) stop() {
	s.mu.Lock()
	s.stopping = true
	if s.exec != nil {
		s.exec.notify = false
	}
	alive := !s.exited
	pid := s.cmd.Process.Pid
	conn := s.conn
	s.mu.Unlock()
	if alive {
		_ = killTree(pid)
	}
	if conn != nil {
		_ = conn.Close()
	}
}
func (m *manager) sessionAction(ctx sdk.Context, s *session, a map[string]any) (any, error) {
	s.mu.Lock()
	action := str(a, "action")
	switch action {
	case "stop":
		s.mu.Unlock()
		s.stop()
		waitDone(s.ended, ctx.Done(), 5000)
		s.mu.Lock()
		exited := s.exited
		s.mu.Unlock()
		state := "stopping"
		if exited {
			state = "stopped"
			m.mu.Lock()
			delete(m.sessions, s.id)
			m.mu.Unlock()
		}
		return jsonText(map[string]any{"sessionID": s.id, "state": state, "artifactDir": s.dir}), nil
	case "execute":
		if s.exited || s.stopping || s.exec != nil && s.exec.state == "running" {
			s.mu.Unlock()
			return nil, errors.New("worker exited/stopping or execution still running")
		}
		source, ok := a["source"].(string)
		if !ok {
			s.mu.Unlock()
			return nil, errors.New("execute requires source")
		}
		x := &execution{id: newID(), state: "running", done: make(chan struct{})}
		x.stdout = filepath.Join(s.dir, x.id+".stdout.log")
		x.stderr = filepath.Join(s.dir, x.id+".stderr.log")
		for _, p := range []string{x.stdout, x.stderr} {
			f, e := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				s.mu.Unlock()
				return nil, e
			}
			f.Close()
		}
		s.exec = x
		data, _ := json.Marshal(map[string]string{"executionID": x.id, "source": source, "stdoutFile": x.stdout, "stderrFile": x.stderr})
		if _, e := s.conn.Write(append(data, '\n')); e != nil {
			x.state = "terminated"
			close(x.done)
			s.mu.Unlock()
			return nil, e
		}
	case "input":
		if s.exited || s.exec == nil || s.exec.state != "running" {
			s.mu.Unlock()
			return nil, errors.New("no running execution to receive stdin")
		}
		text, ok := a["text"].(string)
		if !ok {
			s.mu.Unlock()
			return nil, errors.New("input requires text")
		}
		// Bound input to avoid a blocked stdin pipe monopolizing the session mutex.
		if len(text) > 4096 {
			s.mu.Unlock()
			return nil, errors.New("input limited to 4096 bytes per call")
		}
		s.mu.Unlock()
		_, e := io.WriteString(s.stdin, text)
		if e != nil {
			return nil, e
		}
		s.mu.Lock()
	case "interrupt":
		if runtime.GOOS == "windows" {
			s.mu.Unlock()
			return nil, errors.New("interrupt unsupported on Windows; stop terminates the session and loses state")
		}
		if s.exited || s.exec == nil || s.exec.state != "running" {
			s.mu.Unlock()
			return nil, errors.New("no running execution")
		}
		if e := s.cmd.Process.Signal(os.Interrupt); e != nil {
			s.mu.Unlock()
			return nil, e
		}
	case "read":
	default:
		s.mu.Unlock()
		return nil, errors.New("unknown action")
	}
	x := s.exec
	s.mu.Unlock()
	if x != nil {
		waitDone(x.done, ctx.Done(), max(0, min(30000, number(a, "waitMs", 5000))))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	result := s.infoLocked()
	if x == nil {
		return jsonText(result), nil
	}
	// A later execution must never be confused with the one this call waited on.
	result["state"] = x.state
	result["stdoutFile"] = x.stdout
	result["stderrFile"] = x.stderr
	budget := max(1024, min(16000, number(a, "maxChars", 4000)))
	// Split budgets so a noisy stdout cannot indefinitely starve stderr.
	stdoutBudget := budget
	if hasMore(x.stderr, x.errOffset) {
		stdoutBudget = budget / 2
	}
	out, oe := readOutput(x.stdout, &x.outOffset, stdoutBudget)
	errout, ee := readOutput(x.stderr, &x.errOffset, budget-len(out))
	result["stdout"] = out
	result["stderr"] = errout
	result["moreOutput"] = hasMore(x.stdout, x.outOffset) || hasMore(x.stderr, x.errOffset)
	if oe != nil || ee != nil {
		result["logReadError"] = fmt.Sprintf("stdout=%v; stderr=%v", oe, ee)
	}
	if x.exception != "" {
		summary := strings.SplitN(x.exception, "\n", 2)[0]
		if len(summary) > 500 {
			summary = strings.ToValidUTF8(summary[:500], "�")
		}
		result["error"] = summary
		x.exception = ""
	}
	if x.traceback != "" {
		result["tracebackFile"] = x.traceback
	}
	if action == "execute" && x.state == "running" && !x.notify {
		x.notify = true
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			select {
			case <-m.ctx.Done():
				return
			case <-x.done:
			}
			s.mu.Lock()
			send := x.notify && !s.stopping
			x.notify = false
			state := x.state
			s.mu.Unlock()
			if send {
				m.notifyDetails(ctx, s.owner, "sessionID="+s.id+" executionID="+x.id+" "+state+". Use read for unread output/error details.", map[string]any{"sessionID": s.id, "executionID": x.id, "state": state})
			}
		}()
	} else if x.state != "running" {
		x.notify = false
	}
	return jsonText(result), nil
}
func hasMore(path string, offset int64) bool {
	st, e := os.Stat(path)
	return e == nil && st.Size() > offset
}
func readOutput(path string, offset *int64, budget int) (string, error) {
	if budget <= 0 {
		return "", nil
	}
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	b := make([]byte, budget)
	n, e := f.ReadAt(b, *offset)
	if e != nil && e != io.EOF {
		return "", e
	}
	b = b[:n]
	for len(b) > 0 {
		start := len(b) - 1
		for start > 0 && !utf8.RuneStart(b[start]) {
			start--
		}
		if utf8.FullRune(b[start:]) {
			break
		}
		b = b[:start]
	}
	*offset += int64(len(b))
	return strings.ToValidUTF8(string(b), "�"), nil
}

const bootstrapPythonVersion = "3.13"

// Probe a fresh interpreter: merely importing the package would not establish
// that its .pth hook ran, including for standalone CLI/child Python processes.
const systemCertProbe = `import importlib.metadata as metadata
import ssl
import sys
try:
    metadata.version('pip-system-certs')
except metadata.PackageNotFoundError:
    sys.exit(42)
from pip._vendor import truststore
if ssl.SSLContext is not truststore.SSLContext:
    raise RuntimeError('pip-system-certs is installed but its startup hook is not active')
`

func systemCertificatesReady(python string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-I", "-c", systemCertProbe)
	configureWorker(cmd)
	output, err := cmd.CombinedOutput()
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 42 {
		return false, nil
	}
	return false, fmt.Errorf("system certificate startup check failed for %s: %w; %s; repair the environment before retrying (TLS verification will not be disabled)", python, err, strings.TrimSpace(string(output)))
}

func probeProgram(path string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	configureWorker(cmd)
	if e := cmd.Run(); e != nil {
		return fmt.Errorf("%s cannot run: %w", path, e)
	}
	return nil
}
func privateUV(root string) string {
	name := "uv"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(root, "tools", "uv", name)
}
func findUV(root string) (string, error) {
	if path, e := exec.LookPath("uv"); e == nil {
		return filepath.Abs(path)
	}
	candidates := []string{privateUV(root)}
	if home, e := os.UserHomeDir(); e == nil {
		name := "uv"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		candidates = append(candidates, filepath.Join(home, ".local", "bin", name), filepath.Join(home, ".cargo", "bin", name))
	}
	for _, path := range candidates {
		if _, e := os.Stat(path); e == nil {
			return path, nil
		}
	}
	return "", nil
}

// Existing-but-incomplete environments are errors, not permission to replace.
func (m *manager) privatePythonReady() (bool, error) {
	if _, e := os.Stat(m.python()); e == nil {
		if e = probeProgram(m.python(), "-I", "-c", "import sys"); e != nil {
			return false, e
		}
		return true, nil
	} else if !errors.Is(e, os.ErrNotExist) {
		return false, e
	}
	if _, e := os.Lstat(filepath.Join(m.root, ".venv")); e == nil {
		return false, fmt.Errorf("private environment exists but has no interpreter: %s; it will not be overwritten", filepath.Join(m.root, ".venv"))
	} else if !errors.Is(e, os.ErrNotExist) {
		return false, e
	}
	return false, nil
}
func (m *manager) ensureDefaultPython(ctx sdk.Context, owner string) error {
	select {
	case m.bootstrapGate <- struct{}{}:
	case <-ctx.Done():
		return errors.New("start cancelled while waiting for Python preparation")
	case <-m.ctx.Done():
		return errors.New("extension shutting down")
	}
	releaseGate := true
	defer func() {
		if releaseGate {
			<-m.bootstrapGate
		}
	}()
	ready, e := m.privatePythonReady()
	if e != nil {
		return e
	}
	certsReady := false
	if ready {
		certsReady, e = systemCertificatesReady(m.python())
		if e != nil {
			return e
		}
	}
	uv, e := findUV(m.root)
	if e != nil {
		return e
	}
	if uv != "" {
		if e = probeProgram(uv, "--version"); e != nil {
			return e
		}
	}
	if ready && uv != "" && certsReady {
		return nil
	}
	if e = os.MkdirAll(m.root, 0700); e != nil {
		return e
	}
	// Cross-process exclusion too. Never guess that somebody else's lock is stale.
	lock := filepath.Join(m.root, ".bootstrap-lock")
	if e = os.Mkdir(lock, 0700); e != nil {
		return fmt.Errorf("cannot reserve Python preparation (%s); another instance may be provisioning; do not remove its lock while active: %w", lock, e)
	}
	releaseLock := true
	defer func() {
		if releaseLock {
			_ = os.Remove(lock)
		}
	}()
	// Another process may have finished between the fast-path probe and locking.
	ready, e = m.privatePythonReady()
	if e != nil {
		return e
	}
	uv, e = findUV(m.root)
	if e != nil {
		return e
	}
	if ready {
		certsReady, e = systemCertificatesReady(m.python())
		if e != nil {
			return e
		}
		if uv != "" && certsReady {
			return nil
		}
	}
	dir := filepath.Join(m.root, "bootstrap", newID())
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	stage := filepath.Join(dir, "stage.txt")
	command := bootstrapCommand(m.root, uv, stage, ready, runtime.GOOS)
	if m.completionSink == nil {
		ctx.Notify("Preparing Python for this task. Progress will appear in a separate window. This won't replace your existing Python.", "info")
	}
	result, e := m.shellStartTracked(ctx, owner, map[string]any{"command": command, "cwd": m.root}, true)
	if e != nil {
		return e
	}
	var info struct {
		ID string `json:"shellCommandID"`
	}
	if e = json.Unmarshal([]byte(fmt.Sprint(result)), &info); e != nil {
		return e
	}
	m.mu.Lock()
	c := m.commands[info.ID]
	if m.closed || c == nil {
		m.mu.Unlock()
		if c != nil {
			c.stop()
		}
		return errors.New("extension closed during Python preparation")
	}
	// Keep the lock/gate until the actual process exits, even if the user aborts
	// waiting. Shutdown/session replacement still stops it via the shell registry.
	m.wg.Add(1)
	releaseGate = false
	releaseLock = false
	m.mu.Unlock()
	go func() {
		defer m.wg.Done()
		<-c.done
		c.mu.Lock()
		succeeded := c.state == "succeeded"
		c.mu.Unlock()
		if succeeded {
			_ = os.RemoveAll(dir)            // Successful setup leaves no diagnostic debris.
			_ = os.Remove(filepath.Dir(dir)) // Remove the parent only if empty.
		}
		_ = os.Remove(lock)
		<-m.bootstrapGate
	}()
	select {
	case <-ctx.Done():
		return fmt.Errorf("start cancelled; Python preparation may continue visibly; shellCommandID=%s. On completion, call start again", info.ID)
	case <-m.ctx.Done():
		return errors.New("extension shutting down")
	case <-c.done:
	}
	c.mu.Lock()
	state, detail := c.state, c.err
	c.mu.Unlock()
	if state != "succeeded" {
		step, _ := os.ReadFile(stage)
		return fmt.Errorf("Python preparation %s at %s; shellCommandID=%s: %s", state, strings.TrimSpace(string(step)), info.ID, detail)
	}
	if ready, e = m.privatePythonReady(); e != nil {
		return e
	} else if !ready {
		return fmt.Errorf("Python preparation completed without creating %s; shellCommandID=%s", m.python(), info.ID)
	}
	if certsReady, e = systemCertificatesReady(m.python()); e != nil {
		return e
	} else if !certsReady {
		return fmt.Errorf("Python preparation completed without pip-system-certs in %s; shellCommandID=%s", m.python(), info.ID)
	}
	return nil
}
func psLiteral(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
func shLiteral(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

// System trust is a managed-environment prerequisite, not a browser-specific
// workaround. Browser and other task packages remain independent shell commands.
func bootstrapCommand(root, uv, stage string, ready bool, goos string) string {
	missingUV := uv == ""
	if missingUV {
		name := "uv"
		if goos == "windows" {
			name += ".exe"
		}
		uv = filepath.Join(root, "tools", "uv", name)
	}
	venv := filepath.Join(root, ".venv")
	python := filepath.Join(venv, "bin", "python")
	if goos == "windows" {
		python = filepath.Join(venv, "Scripts", "python.exe")
	}
	if goos == "windows" {
		script := "$U = " + psLiteral(uv) + "\n$V = " + psLiteral(venv) + "\n$P = " + psLiteral(python) + "\n$Stage = " + psLiteral(stage) + "\nfunction Stage([string]$s) { [IO.File]::WriteAllText($Stage, $s); Write-Output $s }\n"
		if missingUV {
			script += "Stage 'Installing uv'\n$env:UV_UNMANAGED_INSTALL = " + psLiteral(filepath.Dir(uv)) + "\n& powershell.exe -NoProfile -ExecutionPolicy Bypass -Command 'Invoke-RestMethod https://astral.sh/uv/install.ps1 | Invoke-Expression'\nif ($LASTEXITCODE -ne 0) { throw 'uv installation failed' }\nif (!(Test-Path -LiteralPath $U -PathType Leaf)) { throw 'uv installer did not create its executable' }\n"
		}
		if !ready {
			script += "Stage 'Checking managed Python " + bootstrapPythonVersion + "'\n$oldPreference = $ErrorActionPreference\n$ErrorActionPreference = 'Continue'\n& $U --system-certs python find --managed-python --no-python-downloads " + bootstrapPythonVersion + " *> $null\n$found = $LASTEXITCODE -eq 0\n$ErrorActionPreference = $oldPreference\nif (!$found) {\n Stage 'Installing Python " + bootstrapPythonVersion + "'\n & $U --system-certs python install " + bootstrapPythonVersion + "\n if ($LASTEXITCODE -ne 0) { throw 'Python installation failed' }\n}\nStage 'Creating private Python environment'\nif (Test-Path -LiteralPath $V) { throw 'Environment appeared during preparation; refusing to overwrite it' }\n& $U --system-certs venv --managed-python --no-python-downloads --python " + bootstrapPythonVersion + " $V\nif ($LASTEXITCODE -ne 0) { throw 'Environment creation failed' }\n"
		}
		script += "Stage 'Checking system certificate support'\n& $P -I -c " + psLiteral(systemCertProbe) + "\n$certStatus = $LASTEXITCODE\nif ($certStatus -eq 42) {\n Stage 'Installing pip-system-certs'\n & $U --system-certs pip install --python $P pip-system-certs\n if ($LASTEXITCODE -ne 0) { throw 'System certificate package installation failed' }\n} elseif ($certStatus -ne 0) { throw 'System certificate startup check failed; repair the environment' }\nStage 'Verifying system certificate startup'\n& $P -I -c " + psLiteral(systemCertProbe) + "\nif ($LASTEXITCODE -ne 0) { throw 'System certificate startup verification failed' }\n"
		return script + "Stage 'Verifying Python'\n& $P -I -c 'import sys; print(sys.version)'\nif ($LASTEXITCODE -ne 0) { throw 'Python verification failed' }\nStage 'Python ready'\n"
	}
	script := "set -eu\nU=" + shLiteral(uv) + "\nV=" + shLiteral(venv) + "\nP=" + shLiteral(python) + "\nSTAGE=" + shLiteral(stage) + "\nstage() { printf '%s' \"$1\" >\"$STAGE\"; printf '%s\\n' \"$1\"; }\n"
	if missingUV {
		installer := filepath.Join(filepath.Dir(stage), "install-uv.sh")
		script += "stage 'Installing uv'\ncurl -LsSf https://astral.sh/uv/install.sh -o " + shLiteral(installer) + "\nUV_UNMANAGED_INSTALL=" + shLiteral(filepath.Dir(uv)) + " sh " + shLiteral(installer) + "\ntest -x \"$U\"\n"
	}
	if !ready {
		script += "stage 'Checking managed Python " + bootstrapPythonVersion + "'\nif ! \"$U\" --system-certs python find --managed-python --no-python-downloads " + bootstrapPythonVersion + " >/dev/null 2>&1; then\n stage 'Installing Python " + bootstrapPythonVersion + "'\n \"$U\" --system-certs python install " + bootstrapPythonVersion + "\nfi\nstage 'Creating private Python environment'\nif [ -e \"$V\" ] || [ -L \"$V\" ]; then printf '%s\\n' 'Environment appeared during preparation; refusing to overwrite it' >&2; exit 1; fi\n\"$U\" --system-certs venv --managed-python --no-python-downloads --python " + bootstrapPythonVersion + " \"$V\"\n"
	}
	script += "stage 'Checking system certificate support'\ncert_status=0\n\"$P\" -I -c " + shLiteral(systemCertProbe) + " || cert_status=$?\nif [ \"$cert_status\" -eq 42 ]; then\n stage 'Installing pip-system-certs'\n \"$U\" --system-certs pip install --python \"$P\" pip-system-certs\nelif [ \"$cert_status\" -ne 0 ]; then\n printf '%s\\n' 'System certificate startup check failed; repair the environment' >&2\n exit 1\nfi\nstage 'Verifying system certificate startup'\n\"$P\" -I -c " + shLiteral(systemCertProbe) + "\n"
	return script + "stage 'Verifying Python'\n\"$P\" -I -c 'import sys; print(sys.version)'\nstage 'Python ready'\n"
}
