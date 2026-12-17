//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

func launchTerminal(exe, port, token string) error {
	cmd := exec.Command(exe, "--shell-runner", port, token)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000010} // CREATE_NEW_CONSOLE
	if e := cmd.Start(); e != nil {
		return e
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
func attachConsole() {
	// Rebind console/null input, but preserve deliberately redirected files or
	// pipes (including the runner's non-interactive lifecycle tests).
	if info, err := os.Stdin.Stat(); err != nil || info.Mode()&os.ModeCharDevice != 0 {
		if f, e := os.OpenFile("CONIN$", os.O_RDONLY, 0); e == nil {
			os.Stdin = f
		}
	}
	if f, e := os.OpenFile("CONOUT$", os.O_WRONLY, 0); e == nil {
		os.Stdout = f
	}
	if f, e := os.OpenFile("CONOUT$", os.O_WRONLY, 0); e == nil {
		os.Stderr = f
	}
}
func configureWorker(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
}                                  // CREATE_NO_WINDOW
func configureShell(cmd *exec.Cmd) {}
func killTree(pid int) error {
	cmd := exec.Command("taskkill.exe", "/PID", fmt.Sprint(pid), "/T", "/F")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	if b, e := cmd.CombinedOutput(); e != nil {
		return fmt.Errorf("taskkill: %w: %s", e, b)
	}
	return nil
}

var kernel32 = syscall.NewLazyDLL("kernel32.dll")
var createJob = kernel32.NewProc("CreateJobObjectW")
var setJob = kernel32.NewProc("SetInformationJobObject")
var assignJob = kernel32.NewProc("AssignProcessToJobObject")

type basicJobLimit struct {
	PerProcessUserTimeLimit, PerJobUserTimeLimit int64
	LimitFlags                                   uint32
	MinimumWorkingSetSize, MaximumWorkingSetSize uintptr
	ActiveProcessLimit                           uint32
	Affinity                                     uintptr
	PriorityClass, SchedulingClass               uint32
}
type extendedJobLimit struct {
	Basic                                                                        basicJobLimit
	IO                                                                           [6]uint64
	ProcessMemoryLimit, JobMemoryLimit, PeakProcessMemoryUsed, PeakJobMemoryUsed uintptr
}

// Kill-on-close contains descendants even if the immediate shell exits first.
func ownProcess(cmd *exec.Cmd) (func(), error) {
	job, _, e := createJob.Call(0, 0)
	if job == 0 {
		return nil, fmt.Errorf("CreateJobObject: %w", e)
	}
	closeJob := func() { _ = syscall.CloseHandle(syscall.Handle(job)) }
	limits := extendedJobLimit{}
	limits.Basic.LimitFlags = 0x2000
	ok, _, e := setJob.Call(job, 9, uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits))
	if ok == 0 {
		closeJob()
		return nil, fmt.Errorf("SetInformationJobObject: %w", e)
	}
	process, e := syscall.OpenProcess(0x0100|0x0001, false, uint32(cmd.Process.Pid))
	if e != nil {
		closeJob()
		return nil, e
	}
	defer syscall.CloseHandle(process)
	ok, _, e = assignJob.Call(job, uintptr(process))
	if ok == 0 {
		closeJob()
		return nil, fmt.Errorf("AssignProcessToJobObject: %w", e)
	}
	return closeJob, nil
}
