package desktoptest

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestBrowserCleanupRequiresAnOwnedProfile(t *testing.T) {
	directory := `C:\Test Root\session`
	for _, test := range []struct {
		command string
		owned   bool
	}{
		{`browser.exe --user-data-dir="C:\Test Root\session\webview\EBWebView"`, true},
		{`browser.exe --user-data-dir="c:\test root\SESSION\pet\webview2"`, true},
		{`browser.exe --user-data-dir="C:\Test Root\session-other\webview"`, false},
		{`browser.exe --user-data-dir="C:\Test Root\session\..\other"`, false},
		{`browser.exe --user-data-dir="C:\Test Root\session"`, false},
		{`browser.exe --user-data-dir="D:\Test Root\session\webview"`, false},
		{`browser.exe --user-data-dir="session\webview"`, false},
		{`browser.exe --user-data-dir="C:\OtherApp\Profile"`, false},
		{`browser.exe --unrelated="C:\Test Root\session\webview"`, false},
	} {
		if got := ownsBrowserProfile(test.command, directory); got != test.owned {
			t.Errorf("profile ownership mismatch: %q = %v", test.command, got)
		}
	}
}

func TestTemporaryDataWaitsForFileReleaseAndReportsTimeout(t *testing.T) {
	for _, releases := range []bool{true, false} {
		directory := filepath.Join(t.TempDir(), "browser")
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
		path, err := windows.UTF16PtrFromString(filepath.Join(directory, "locked.data"))
		if err != nil {
			t.Fatal(err)
		}
		handle, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.CREATE_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			t.Fatal(err)
		}
		deadline := 100 * time.Millisecond
		if releases {
			deadline = 3 * time.Second
			go func() { time.Sleep(150 * time.Millisecond); windows.CloseHandle(handle) }()
		} else {
			defer windows.CloseHandle(handle)
		}
		err = removeTemporaryData(directory, deadline)
		if releases {
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(directory); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("released fixture remains: %v", err)
			}
		} else if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			t.Fatalf("persistent file lock must remain an error: %v", err)
		}
	}
}

func TestIsDescendantStopsOnParentCycles(t *testing.T) {
	parents := map[uint32]uint32{
		10: 20,
		20: 30,
		30: 10,
		40: 40,
		50: 100,
		51: 50,
	}
	if isDescendant(parents, 10, 100) || isDescendant(parents, 40, 100) {
		t.Fatal("cycles must not loop forever or match an unrelated root")
	}
	if !isDescendant(parents, 100, 100) || !isDescendant(parents, 51, 100) {
		t.Fatal("root and its descendants must still match")
	}
}
