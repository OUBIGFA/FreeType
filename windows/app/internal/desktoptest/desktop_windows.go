package desktoptest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func Run(t *testing.T, command *exec.Cmd) {
	t.Helper()
	data := t.TempDir()
	command.Env = append(command.Env, "APPDATA="+data, "LOCALAPPDATA="+data, "WEBVIEW2_USER_DATA_FOLDER="+filepath.Join(data, "webview"))
	name, _ := windows.UTF16PtrFromString(fmt.Sprintf("FreeType-private-%d-%d", os.Getpid(), time.Now().UnixNano()))
	user := windows.NewLazySystemDLL("user32.dll")
	desktop, _, err := user.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x1ff, 0)
	if desktop == 0 {
		t.Fatal(err)
	}
	defer user.NewProc("CloseDesktop").Call(desktop)
	log, err := os.Create(filepath.Join(data, "child.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	if err := windows.SetHandleInformation(windows.Handle(log.Fd()), windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
		t.Fatal(err)
	}
	startup := windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfo{})), Desktop: name, Flags: windows.STARTF_USESTDHANDLES, StdOutput: windows.Handle(log.Fd()), StdErr: windows.Handle(log.Fd())}
	environment := utf16.Encode([]rune(strings.Join(command.Environ(), "\x00") + "\x00\x00"))
	arguments := make([]string, len(command.Args))
	for index, argument := range command.Args {
		arguments[index] = windows.EscapeArg(argument)
	}
	line, _ := windows.UTF16PtrFromString(strings.Join(arguments, " "))
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		t.Fatal(err)
	}
	var process windows.ProcessInformation
	if err := windows.CreateProcess(nil, line, nil, nil, true, windows.CREATE_UNICODE_ENVIRONMENT|windows.CREATE_SUSPENDED, &environment[0], nil, &startup, &process); err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process.Process)
	defer windows.CloseHandle(process.Thread)
	if err := windows.AssignProcessToJobObject(job, process.Process); err != nil {
		windows.TerminateProcess(process.Process, 1)
		t.Fatal(err)
	}
	windows.ResumeThread(process.Thread)
	result, err := windows.WaitForSingleObject(process.Process, 90000)
	var exit uint32
	windows.GetExitCodeProcess(process.Process, &exit)
	windows.TerminateJobObject(job, 0)
	windows.WaitForSingleObject(process.Process, 5000)
	deadline := time.Now().Add(5 * time.Second)
	for {
		var accounting struct {
			UserTime, KernelTime, PeriodUserTime, PeriodKernelTime           int64
			PageFaults, TotalProcesses, ActiveProcesses, TerminatedProcesses uint32
		}
		if err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&accounting)), uint32(unsafe.Sizeof(accounting)), nil); err != nil {
			t.Fatal(err)
		}
		if accounting.ActiveProcesses == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("test browser subprocesses did not exit")
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(time.Second)
	output, _ := os.ReadFile(log.Name())
	if result != windows.WAIT_OBJECT_0 || exit != 0 {
		t.Fatalf("private desktop exit=%d wait=%d err=%v\n%s", exit, result, err, output)
	}
	t.Logf("%s", output)
}
