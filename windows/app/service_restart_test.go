package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// FREETYPE_INSTANCE disables the desktop UI and isolates pipes, data and mutexes;
// this exercises the shipped service without touching the installed input method.
func isolatedService(t *testing.T) (*pipeClient, string) {
	t.Helper()
	exe := os.Getenv("FREETYPE_TEST_SERVER")
	if exe == "" {
		t.Skip("run with the freshly built service")
	}
	root := t.TempDir()
	resources := filepath.Join(root, "resources")
	if err := os.MkdirAll(filepath.Join(resources, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	bytes, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(serverExe(resources), bytes, 0700); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "data")
	if err = os.MkdirAll(data, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(resources, "lexicon.tsv"), []byte("ni\t你\t10000\nhao\t好\t10000\nni hao\t你好\t10000\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREETYPE_INSTANCE", fmt.Sprintf("restart-%d-%d", os.Getpid(), time.Now().UnixNano()))
	t.Setenv("FREETYPE_DATA_DIR", data)
	t.Setenv("FREETYPE_RESOURCE_DIR", resources)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	client, err := newPipeClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = client.Call(op("shutdown"))
		client.close()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			name, _ := windows.UTF16PtrFromString(`Local\FreeType.Server-` + os.Getenv("FREETYPE_INSTANCE"))
			h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
			if err == windows.ERROR_FILE_NOT_FOUND {
				return
			}
			if err == nil {
				windows.CloseHandle(h)
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Error("isolated service did not exit")
	})
	if err = ensureServer(client, resources, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	return client, resources
}

func TestRestartRealServicePreservesDataAndChangesProcess(t *testing.T) {
	client, resources := isolatedService(t)
	var err error
	var before, after uint32
	if err = windows.GetNamedPipeServerProcessId(windows.Handle(client.file.Fd()), &before); err != nil {
		t.Fatal(err)
	}
	config := defaultConfig()
	config.ThemeMode = "dark"
	config.UpdateProxy, config.CustomUpdateProxy = "custom", "https://mirror.example/gh/"
	if _, err = client.Call(op("set_config", "config", config)); err != nil {
		t.Fatal(err)
	}
	if _, err = client.Call(op("add_user_word", "word", "重启保留词", "pinyin", "chong qi bao liu ci")); err != nil {
		t.Fatal(err)
	}
	const version = "2026.11.30.1"
	source := filepath.Join(resources, "new.tsv")
	if err := os.WriteFile(source, []byte("xin ci\t更新验证词\t90000\n"), 0600); err != nil {
		t.Fatal(err)
	}
	compiled := filepath.Join(resources, "updated.ftd")
	command := exec.Command(serverExe(resources), "--compile-lexicon", source, compiled)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", output, err)
	}
	index, err := os.ReadFile(compiled)
	if err != nil {
		t.Fatal(err)
	}
	pkg := buildPackageFiles(t, version, "FTD2", map[string][]byte{"lexicon.ftd": index, "english.txt": []byte("github\n")}, nil)
	feed := dataFeed(t, new(atomic.Int32), map[string]builtPackage{version: pkg})
	manager, err := newDataUpdates(client, feed.Client(), feed.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.downloadAvailable(context.Background()); err != nil {
		t.Fatal(err)
	}
	if state := manager.snapshot(); state.Status.Pending != version || state.Status.Active == version {
		t.Fatalf("download: %+v", state)
	}
	settings := newSettings(client, "0.0.1")
	settings.inline = true
	settings.refresh()
	settings.dataUpdates = manager
	settings.onRestartService = func() error { return restartServer(client, resources, 20*time.Second) }
	settings.restartService()
	state := settings.dataUpdate
	if state.Status.Active != version || state.Status.Pending != "" || !strings.Contains(state.Message, version) || strings.Contains(state.Message, "下次") {
		t.Fatalf("重启后词库状态错误: %+v %s", state, settings.notice)
	}
	if err = windows.GetNamedPipeServerProcessId(windows.Handle(client.file.Fd()), &after); err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Fatal("restart returned the old process")
	}
	r, err := client.Call(op("get_config"))
	if err != nil || r.Config == nil || r.Config.CustomUpdateProxy != config.CustomUpdateProxy || r.Config.ThemeMode != "dark" {
		t.Fatalf("config lost: %+v %v", r, err)
	}
	r, err = client.Call(op("list_user_words"))
	if err != nil || len(r.UserWords) != 1 || r.UserWords[0].Word != "重启保留词" {
		t.Fatalf("learning lost: %+v %v", r, err)
	}
}
