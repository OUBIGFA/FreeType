package desktoptest

import (
	"os"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type Usage struct {
	CPU                      time.Duration
	WorkingSet, PrivateBytes uint64
	Processes                int
}

func Resources(t *testing.T) Usage {
	return ProcessResources(t, uint32(os.Getpid()))
}

func ProcessResources(t *testing.T, root uint32) Usage {
	t.Helper()
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(snapshot)
	parents := map[uint32]uint32{}
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		parents[entry.ProcessID] = entry.ParentProcessID
	}
	var usage Usage
	for pid := range parents {
		current := pid
		for current != root && current != 0 {
			parent := parents[current]
			if parent == current {
				break
			}
			current = parent
		}
		if current != root {
			continue
		}
		handle, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, pid)
		if err != nil {
			continue
		}
		var created, exited, kernel, user windows.Filetime
		if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err == nil {
			usage.CPU += time.Duration((uint64(kernel.HighDateTime)<<32|uint64(kernel.LowDateTime))+(uint64(user.HighDateTime)<<32|uint64(user.LowDateTime))) * 100
		}
		var memory struct {
			Size, Faults                                                                             uint32
			Peak, Working, PeakPaged, Paged, PeakNonpaged, Nonpaged, Pagefile, PeakPagefile, Private uintptr
		}
		memory.Size = uint32(unsafe.Sizeof(memory))
		ok, _, _ := windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo").Call(uintptr(handle), uintptr(unsafe.Pointer(&memory)), uintptr(memory.Size))
		if ok != 0 {
			usage.WorkingSet += uint64(memory.Working)
			usage.PrivateBytes += uint64(memory.Private)
			usage.Processes++
		}
		windows.CloseHandle(handle)
	}
	return usage
}
