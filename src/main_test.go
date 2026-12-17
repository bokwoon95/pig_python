package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 4 && os.Args[1] == "--shell-runner" {
		os.Exit(runShell(os.Args[2], os.Args[3]))
	}
	os.Exit(m.Run())
}
func newTestManager(t *testing.T) *manager {
	t.Helper()
	m := newManager(t.TempDir())
	bundle, err := filepath.Abs("..") // go test runs in the src package directory.
	if err != nil {
		t.Fatal(err)
	}
	m.bundleDir = bundle
	return m
}
func decodeResult(t *testing.T, v any, e error) map[string]any {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
	var r map[string]any
	if e = json.Unmarshal([]byte(fmt.Sprint(v)), &r); e != nil {
		t.Fatal(e, v)
	}
	return r
}
func TestIncrementalUTF8(t *testing.T) {
	p := filepath.Join(t.TempDir(), "log")
	data := []byte("abc🙂def")
	if e := os.WriteFile(p, data, 0600); e != nil {
		t.Fatal(e)
	}
	var offset int64
	got, e := readOutput(p, &offset, 5)
	if e != nil || got != "abc" || offset != 3 {
		t.Fatal(got, offset, e)
	}
	got, e = readOutput(p, &offset, 10)
	if e != nil || got != "🙂def" || offset != int64(len(data)) {
		t.Fatal(got, offset, e)
	}
	got, e = readOutput(p, &offset, 10)
	if e != nil || got != "" {
		t.Fatal(got, e)
	}
	if e = os.WriteFile(p, append(data, []byte("more")...), 0600); e != nil {
		t.Fatal(e)
	}
	got, e = readOutput(p, &offset, 10)
	if e != nil || got != "more" {
		t.Fatal(got, e)
	}
}
func TestPersistentPython(t *testing.T) {
	python := os.Getenv("PIG_TEST_PYTHON")
	if python == "" {
		t.Skip("set PIG_TEST_PYTHON to an existing interpreter")
	}
	m := newTestManager(t)
	defer m.shutdown()
	notices := make(chan string, 8)
	m.completionSink = func(_, content string) { notices <- content }
	v, e := m.start(sdk.Context{}, "owner", map[string]any{"python": python, "cwd": m.root})
	r := decodeResult(t, v, e)
	sid := r["sessionID"].(string)
	s := m.sessions[sid]
	call := func(action string, extra map[string]any) map[string]any {
		t.Helper()
		a := map[string]any{"action": action, "sessionID": sid, "waitMs": 3000, "maxChars": 1024}
		for k, v := range extra {
			a[k] = v
		}
		v, e := m.sessionAction(sdk.Context{}, s, a)
		return decodeResult(t, v, e)
	}
	execute := func(source string) map[string]any {
		t.Helper()
		return call("execute", map[string]any{"source": source})
	}
	if r = execute("answer=40\nprint('ready')"); r["state"] != "completed" || r["stdout"] != "ready\n" {
		t.Fatal(r)
	}
	if r = execute("answer+=2\nprint(answer)"); r["stdout"] != "42\n" {
		t.Fatal(r)
	}
	if r = execute("import os,sys\nos.write(1,b'native\\n')\nprint('err',file=sys.stderr)"); r["stdout"] != "native\n" || r["stderr"] != "err\n" {
		t.Fatal(r)
	}
	if r = execute("raise ValueError('test error')"); r["state"] != "failed" || r["error"] != "ValueError: test error" {
		t.Fatal(r)
	}
	if _, e = os.Stat(r["tracebackFile"].(string)); e != nil {
		t.Fatal(e)
	}
	if r = call("read", nil); r["error"] != nil || r["stdout"] != "" {
		t.Fatal("repeated output/error", r)
	}
	if r = execute("print(answer)"); r["stdout"] != "42\n" {
		t.Fatal("state lost after error", r)
	}
	if r = execute("print('x'*5000)"); r["moreOutput"] != true {
		t.Fatal(r)
	}
	all := r["stdout"].(string)
	for i := 0; i < 20 && r["moreOutput"] == true; i++ {
		r = call("read", nil)
		all += r["stdout"].(string)
	}
	if len(all) != 5001 {
		t.Fatal("incremental output length", len(all))
	}
	// Blocking input returns immediately; stdin is not source code.
	r = call("execute", map[string]any{"source": "print(input('Name: '))", "waitMs": 0})
	if r["state"] != "running" {
		t.Fatal(r)
	}
	r = call("input", map[string]any{"text": "Alice\n"})
	if r["state"] != "completed" || !strings.Contains(r["stdout"].(string), "Alice") {
		t.Fatal(r)
	}
	// Notification may have won the race with input observing completion. Drain it.
	time.Sleep(30 * time.Millisecond)
	for len(notices) > 0 {
		<-notices
	}
	r = call("execute", map[string]any{"source": "import time\ntime.sleep(.15)\nprint('async')", "waitMs": 0})
	if r["state"] != "running" {
		t.Fatal(r)
	}
	select {
	case notice := <-notices:
		if !strings.Contains(notice, sid) || !strings.Contains(notice, "executionID=") {
			t.Fatal(notice)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing background notification")
	}
	r = call("read", nil)
	if r["stdout"] != "async\n" || r["state"] != "completed" {
		t.Fatal(r)
	}
	select {
	case notice := <-notices:
		t.Fatal("duplicate notification", notice)
	case <-time.After(50 * time.Millisecond):
	}
	// A second interpreter is genuinely independent.
	v, e = m.start(sdk.Context{}, "owner", map[string]any{"python": python, "cwd": m.root})
	other := decodeResult(t, v, e)
	s2 := m.sessions[other["sessionID"].(string)]
	v, e = m.sessionAction(sdk.Context{}, s2, map[string]any{"action": "execute", "source": "print('answer' in globals())", "waitMs": 3000})
	if rr := decodeResult(t, v, e); rr["stdout"] != "False\n" {
		t.Fatal(rr)
	}
	call("stop", nil)
	m.stopOwner("owner")
	waitDone(s2.ended, nil, 3000)
	select {
	case <-s2.ended:
	default:
		t.Fatal("session shutdown left Python running")
	}
	if m.closed {
		t.Fatal("session replacement permanently disabled the extension")
	}
}

// Real runner subprocess and real OS shell; no Python dependency or terminal UI
// required by this harness. Production launches the same runner in a new window.
func runShellTest(t *testing.T, command, log string, stop bool, dismiss ...string) ([]shellEvent, string) {
	t.Helper()
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	exe, _ := os.Executable()
	token := randomToken()
	cmd := exec.Command(exe, "--shell-runner", fmt.Sprint(listener.Addr().(*net.TCPAddr).Port), token)
	configureWorker(cmd)
	input, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	defer input.Close()
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait(); close(exited) }()
	defer func() { _ = cmd.Process.Kill(); <-exited }()
	listener.(*net.TCPListener).SetDeadline(time.Now().Add(10 * time.Second))
	conn, e := listener.Accept()
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	decoder := json.NewDecoder(bufio.NewReader(conn))
	var ready shellEvent
	if e = decoder.Decode(&ready); e != nil || ready.Token != token {
		t.Fatal(ready, e)
	}
	shell := "sh"
	if runtime.GOOS == "windows" {
		shell = "powershell"
	}
	spec := shellSpec{ID: newID(), Command: command, Cwd: t.TempDir(), Shell: shell, OutputFile: log}
	if e = json.NewEncoder(conn).Encode(spec); e != nil {
		t.Fatal(e)
	}
	events := []shellEvent{}
	for {
		var event shellEvent
		if e = decoder.Decode(&event); e != nil {
			t.Fatal(e)
		}
		events = append(events, event)
		if event.State == "running" {
			if stop {
				_ = json.NewEncoder(conn).Encode(map[string]string{"action": "stop"})
			}
			continue
		}
		break
	}
	if len(dismiss) != 0 && events[len(events)-1].State == "failed" && !stop {
		// Completion arrived with stdin still open: the user need not dismiss
		// the terminal before the agent learns the exit code.
		select {
		case err := <-exited:
			t.Fatalf("failed terminal exited before dismissal: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
		if dismiss[0] == "enter" {
			if _, e = io.WriteString(input, "\n"); e != nil {
				t.Fatal(e)
			}
		} else {
			_ = conn.Close() // Extension stop/shutdown must dismiss a held terminal.
		}
	}
	if len(dismiss) == 0 {
		_ = input.Close() // No interactive terminal in this harness: dismiss by EOF.
	}
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("terminal runner did not exit after success, stop, or dismissal")
	}
	content := ""
	if log != "" {
		b, _ := os.ReadFile(log)
		content = string(b)
	}
	return events, content
}
func TestShellCaptureAndExit(t *testing.T) {
	command := "printf 'hello\\n'; printf 'oops\\n' >&2; exit 7"
	if runtime.GOOS == "windows" {
		command = "Write-Output 'hello'; [Console]::Error.WriteLine('oops'); exit 7"
	}
	log := filepath.Join(t.TempDir(), "combined.log")
	events, content := runShellTest(t, command, log, false)
	last := events[len(events)-1]
	// Match output lines, not the command text now echoed in the header.
	output := strings.ReplaceAll(content, "\r\n", "\n")
	if last.State != "failed" || last.ExitCode == nil || *last.ExitCode != 7 || !strings.Contains(output, "\nhello\n") || !strings.Contains(output, "\noops\n") {
		t.Fatal(events, content)
	}
	// The runner itself enforces exclusive creation, not just an earlier check.
	events, _ = runShellTest(t, command, log, false)
	if len(events) != 1 || events[0].State != "failed" {
		t.Fatal(events)
	}
}
func TestShellStop(t *testing.T) {
	command := "sleep 30"
	if runtime.GOOS == "windows" {
		command = "Start-Sleep -Seconds 30"
	}
	events, _ := runShellTest(t, command, "", true)
	last := events[len(events)-1]
	if last.ExitCode == nil || *last.ExitCode == 0 {
		t.Fatal(events)
	}
}
func TestShellSuccess(t *testing.T) {
	events, _ := runShellTest(t, "exit 0", "", false)
	last := events[len(events)-1]
	if last.State != "succeeded" || last.ExitCode == nil || *last.ExitCode != 0 {
		t.Fatal(events)
	}
}

func TestShellTerminalLifetime(t *testing.T) {
	for _, tc := range []struct {
		name, command, dismiss string
		stop                   bool
	}{
		{"success", "exit 0", "immediate", false},
		{"failure-enter", "exit 7", "enter", false},
		{"failure-shutdown", "exit 7", "close", false},
		{"explicit-stop", "sleep 30", "immediate", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command := tc.command
			if tc.stop && runtime.GOOS == "windows" {
				command = "Start-Sleep -Seconds 30"
			}
			runShellTest(t, command, "", tc.stop, tc.dismiss)
		})
	}
}

// Exercise the real SDK after its originating tool response, not just an
// injected callback. This verifies retained-context delivery and provenance.
func TestCompletionWireAndSessionIsolation(t *testing.T) {
	host, client := net.Pipe()
	defer host.Close()
	defer client.Close()
	m := newManager(t.TempDir())
	defer m.shutdown()
	captured := make(chan sdk.Context, 1)
	ext := sdk.New("completion-test")
	ext.Tool("capture", "test", sdk.Schema{"type": "object"}, func(ctx sdk.Context, _ map[string]any) (any, error) { captured <- ctx; return "ok", nil })
	finished := make(chan struct{})
	go func() { defer close(finished); _ = ext.RunWithConn(client) }()
	send := func(v any) {
		t.Helper()
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		var size [4]byte
		binary.BigEndian.PutUint32(size[:], uint32(len(b)))
		host.SetWriteDeadline(time.Now().Add(3 * time.Second))
		if _, e = host.Write(append(size[:], b...)); e != nil {
			t.Fatal(e)
		}
	}
	recv := func() map[string]any {
		t.Helper()
		host.SetReadDeadline(time.Now().Add(3 * time.Second))
		var size [4]byte
		if _, e := io.ReadFull(host, size[:]); e != nil {
			t.Fatal(e)
		}
		n := binary.BigEndian.Uint32(size[:])
		if n > 1<<20 {
			t.Fatal("oversized frame")
		}
		b := make([]byte, n)
		if _, e := io.ReadFull(host, b); e != nil {
			t.Fatal(e)
		}
		var v map[string]any
		if e := json.Unmarshal(b, &v); e != nil {
			t.Fatal(e)
		}
		return v
	}
	recv() // registration
	state := func(owner string) map[string]any {
		return map[string]any{"session": map[string]any{"sessionId": owner, "sessionName": "", "sessionFile": ""}}
	}
	send(map[string]any{"type": "ready", "ready": map[string]any{"cwd": m.root, "mode": "rpc", "state": state("owner")}})
	send(map[string]any{"type": "request", "id": "capture-1", "request": map[string]any{"method": "tool_call", "tool": "capture", "tool_call_id": "tc-1", "args": map[string]any{}}})
	for {
		v := recv()
		if v["type"] == "response" {
			break
		}
	}
	ctx := <-captured
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		m.notifyDetails(ctx, "owner", "shellCommandID="+newID()+" succeeded exitCode=0", map[string]any{"command": "Write-Output 'not repeated to model'", "state": "succeeded", "exitCode": 0})
	}()
	var call map[string]any
	var id any
	for {
		v := recv()
		if v["type"] == "call" {
			call = v["call"].(map[string]any)
			id = v["id"]
			break
		}
	}
	if call["method"] != "sendMessage" || call["parent_request_id"] != nil {
		t.Fatal("not a retained custom-message call", call)
	}
	args := call["args"].(map[string]any)
	message := args["message"].(map[string]any)
	options := args["options"].(map[string]any)
	if message["customType"] != "pig_python.completed" || message["display"] != true || options["deliverAs"] != "followUp" || options["triggerTurn"] != true {
		t.Fatal(args)
	}
	if message["details"].(map[string]any)["command"] != "Write-Output 'not repeated to model'" || strings.Contains(message["content"].(string), "Write-Output") {
		t.Fatal("command must be renderer details, not repeated model context", message)
	}
	send(map[string]any{"type": "call_result", "id": id, "call_result": map[string]any{"result": map[string]any{}}})
	select {
	case <-sent:
	case <-time.After(3 * time.Second):
		t.Fatal("notification blocked after response")
	}
	// Apply a replacement identity, then use a tool request as an ordering barrier.
	send(map[string]any{"type": "notify", "notify": map[string]any{"method": "state_update", "args": map[string]any{"state": state("other")}}})
	send(map[string]any{"type": "request", "id": "capture-2", "request": map[string]any{"method": "tool_call", "tool": "capture", "tool_call_id": "tc-2", "args": map[string]any{}}})
	for {
		v := recv()
		if v["type"] == "response" {
			break
		}
	}
	<-captured
	suppressed := make(chan struct{})
	go func() { defer close(suppressed); m.notify(ctx, "owner", "must not reach replacement session") }()
	select {
	case <-suppressed:
	case <-time.After(time.Second):
		t.Fatal("cross-session notification was not suppressed")
	}
	host.Close()
	client.Close()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("SDK shutdown blocked")
	}
}

func TestBrokenEnvironmentNotOverwritten(t *testing.T) {
	m := newTestManager(t)
	defer m.shutdown()
	dir := filepath.Join(m.root, ".venv")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	marker := filepath.Join(dir, "keep.txt")
	if e := os.WriteFile(marker, []byte("existing user data"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := m.ensureDefaultPython(sdk.Context{}, "owner"); e == nil {
		t.Fatal("incomplete environment was accepted")
	}
	data, e := os.ReadFile(marker)
	if e != nil || string(data) != "existing user data" {
		t.Fatal("existing environment was changed", e)
	}
	if len(m.commands) != 0 {
		t.Fatal("provisioning launched despite existing incomplete environment")
	}
}

func TestAutomaticBootstrapAndReuse(t *testing.T) {
	if os.Getenv("PIG_TEST_BOOTSTRAP") != "1" {
		t.Skip("PIG_TEST_BOOTSTRAP=1 provisions a fresh test environment; may download managed Python")
	}
	m := newTestManager(t)
	defer m.shutdown()
	notices := make(chan string, 2)
	m.completionSink = func(_, s string) { notices <- s }
	result, e := m.start(sdk.Context{}, "owner", map[string]any{"cwd": m.root})
	info := decodeResult(t, result, e)
	s := m.sessions[info["sessionID"].(string)]
	source := fmt.Sprintf("import ssl, subprocess, sys\nfrom pip._vendor import truststore\nassert ssl.SSLContext is truststore.SSLContext\nsubprocess.run([sys.executable, '-I', '-c', %q], check=True)\nprint(40 + 2)", systemCertProbe)
	result, e = m.sessionAction(sdk.Context{}, s, map[string]any{"action": "execute", "source": source, "waitMs": 3000})
	if output := decodeResult(t, result, e); output["stdout"] != "42\n" {
		t.Fatal(output)
	}
	if len(notices) != 0 {
		t.Fatal("duplicate bootstrap/completed-execution notification")
	}
	count := len(m.commands)
	result, e = m.start(sdk.Context{}, "owner", map[string]any{"cwd": m.root})
	decodeResult(t, result, e)
	if len(m.commands) != count {
		t.Fatal("warm start launched another provisioning command")
	}
	// An existing healthy venv missing the prerequisite must be repaired in
	// place, but an explicitly supplied interpreter must never be modified.
	marker := filepath.Join(m.root, ".venv", "keep.txt")
	if e = os.WriteFile(marker, []byte("keep existing environment"), 0600); e != nil {
		t.Fatal(e)
	}
	uv, e := findUV(m.root)
	if e != nil || uv == "" {
		t.Fatal("uv unavailable after preparation", e)
	}
	cmd := exec.Command(uv, "--system-certs", "pip", "uninstall", "--python", m.python(), "pip-system-certs")
	configureWorker(cmd)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(output))
	}
	if _, err := m.start(sdk.Context{}, "owner", map[string]any{"python": m.python(), "cwd": m.root}); err == nil || !strings.Contains(err.Error(), "needs pip-system-certs") {
		t.Fatal("explicit interpreter did not report the missing prerequisite", err)
	}
	if len(m.commands) != count {
		t.Fatal("explicit interpreter launched provisioning")
	}
	result, e = m.start(sdk.Context{}, "owner", map[string]any{"cwd": m.root})
	decodeResult(t, result, e)
	if ready, err := systemCertificatesReady(m.python()); err != nil || !ready {
		t.Fatal("missing certificate prerequisite was not repaired", ready, err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "keep existing environment" {
		t.Fatal("existing environment was replaced", err)
	}
	count = len(m.commands)
	result, e = m.start(sdk.Context{}, "owner", map[string]any{"cwd": m.root})
	decodeResult(t, result, e)
	if len(m.commands) != count {
		t.Fatal("repaired environment was provisioned again")
	}
}
