package mascot

import (
	"fmt"
	"reflect"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func withStoreLock(dataDir string, operation func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name := syscall.StringToUTF16Ptr(`Local\FreeTypeMascotStorage-` + syncNameSuffix(dataDir))
	handle, _, err := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if handle == 0 {
		return err
	}
	defer windows.CloseHandle(windows.Handle(handle))
	result, err := windows.WaitForSingleObject(windows.Handle(handle), 2000)
	if result != windows.WAIT_OBJECT_0 && result != windows.WAIT_ABANDONED {
		return fmt.Errorf("吉祥物配置忙：%v", err)
	}
	defer kernel32.NewProc("ReleaseMutex").Call(handle)
	return operation()
}

func UpdateSettings(dataDir string, edit func(*Settings)) (Settings, error) {
	var result Settings
	err := withStoreLock(dataDir, func() error {
		current, ok := TryLoadSettings(dataDir)
		if !ok {
			return fmt.Errorf("吉祥物设置无法读取；原文件已保留")
		}
		edit(&current)
		result = current.Sanitized()
		return saveSettings(dataDir, result)
	})
	return result, err
}

func SaveSettingsChanges(dataDir string, before, after Settings) (Settings, error) {
	return UpdateSettings(dataDir, func(current *Settings) {
		oldValue, newValue, destination := reflect.ValueOf(before), reflect.ValueOf(after), reflect.ValueOf(current).Elem()
		for index := 0; index < oldValue.NumField(); index++ {
			if !reflect.DeepEqual(oldValue.Field(index).Interface(), newValue.Field(index).Interface()) {
				destination.Field(index).Set(newValue.Field(index))
			}
		}
	})
}
