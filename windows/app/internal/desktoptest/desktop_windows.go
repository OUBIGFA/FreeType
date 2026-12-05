package desktoptest

import (
	"errors"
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
	t.Cleanup(func() {
		if err := removeTemporaryData(data, 10*time.Second); err != nil {
			t.Errorf("private desktop data was not released: %v", err)
		}
	})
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
	if err := stopTestBrowsers(data); err != nil {
		t.Fatalf("private desktop browser did not exit: %v", err)
	}
	output, _ := os.ReadFile(log.Name())
	if result != windows.WAIT_OBJECT_0 || exit != 0 {
		t.Fatalf("private desktop exit=%d wait=%d err=%v\n%s", exit, result, err, output)
	}
	t.Logf("%s", output)
}

func stopTestBrowsers(directory string) error {
	type browserProcess struct {
		handle windows.Handle
		pid    uint32
	}
	var browsers []browserProcess
	defer func() {
		for _, browser := range browsers {
			windows.CloseHandle(browser.handle)
		}
	}()
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), "msedgewebview2.exe") {
			continue
		}
		handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, entry.ProcessID)
		if err != nil {
			continue
		}
		var required uint32
		windows.NtQueryInformationProcess(handle, windows.ProcessCommandLineInformation, nil, 0, &required)
		if required < uint32(unsafe.Sizeof(windows.NTUnicodeString{})) || required > 1<<20 {
			windows.CloseHandle(handle)
			continue
		}
		buffer := make([]byte, required)
		queryError := windows.NtQueryInformationProcess(handle, windows.ProcessCommandLineInformation, unsafe.Pointer(&buffer[0]), required, &required)
		if queryError != nil || !ownsBrowserProfile((*windows.NTUnicodeString)(unsafe.Pointer(&buffer[0])).String(), directory) {
			windows.CloseHandle(handle)
			continue
		}
		browsers = append(browsers, browserProcess{handle: handle, pid: entry.ProcessID})
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return err
	}
	for _, browser := range browsers {
		windows.TerminateProcess(browser.handle, 0)
	}
	var waitErrors []error
	for _, browser := range browsers {
		wait, waitError := windows.WaitForSingleObject(browser.handle, 5000)
		if wait != windows.WAIT_OBJECT_0 {
			waitErrors = append(waitErrors, fmt.Errorf("test browser %d retained its profile: wait=%d err=%v", browser.pid, wait, waitError))
		}
	}
	return errors.Join(waitErrors...)
}

func ownsBrowserProfile(commandLine, directory string) bool {
	arguments, err := windows.DecomposeCommandLine(commandLine)
	if err != nil {
		return false
	}
	for _, argument := range arguments {
		if profile, ok := strings.CutPrefix(argument, "--user-data-dir="); ok {
			if !filepath.IsAbs(directory) || !filepath.IsAbs(profile) {
				return false
			}
			relative, err := filepath.Rel(strings.ToLower(directory), strings.ToLower(filepath.Clean(profile)))
			return err == nil && relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
		}
	}
	return false
}

func removeTemporaryData(directory string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		err := os.RemoveAll(directory)
		if err == nil {
			return nil
		}
		if (!errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_LOCK_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_USER_MAPPED_FILE)) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
}
