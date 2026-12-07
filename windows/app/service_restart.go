package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// --stop saves through the existing shutdown protocol. Wait for both the engine
// and its supervisor to exit: a status reply from the old engine is not a restart.
func restartServer(backend Backend, resources string, timeout time.Duration) error {
	exe := serverExe(resources)
	if _, err := os.Stat(exe); err != nil {
		return fmt.Errorf("找不到输入法服务程序：%w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	suffix := ""
	if instance := os.Getenv("FREETYPE_INSTANCE"); instance != "" {
		suffix = "-" + instance
	}
	cmd := exec.CommandContext(ctx, exe, "--stop")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("服务未完成保存和退出：%w", err)
	}
	for {
		stopped := true
		for _, role := range []string{"Server", "Watchdog"} {
			name, _ := windows.UTF16PtrFromString(`Local\FreeType.` + role + suffix)
			h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
			if err == windows.ERROR_FILE_NOT_FOUND {
				continue
			}
			if err != nil {
				return fmt.Errorf("无法核对旧服务：%w", err)
			}
			// Do not hold a reference during the wait: it would keep the mutex
			// alive and make the new process believe the old instance still exists.
			windows.CloseHandle(h)
			stopped = false
		}
		if stopped {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("等待旧服务退出超时")
		case <-time.After(50 * time.Millisecond):
		}
	}
	deadline, _ := ctx.Deadline()
	if time.Until(deadline) <= 0 {
		return fmt.Errorf("重启服务超时")
	}
	return ensureServer(backend, resources, time.Until(deadline))
}

func (s *settings) restartService() {
	if s.restarting || s.resetting || s.onRestartService == nil {
		return
	}
	if s.syncBusy != "" || s.enhancementBusy || s.modelBusy || s.dictionaryBusy || s.voiceBusy() {
		s.notice = "正在处理数据，请稍后重启服务"
		return
	}
	manager := s.autoSync
	if manager != nil && !manager.gate.TryLock() {
		s.notice = "同步正在进行，请稍后重启服务"
		return
	}
	data := s.dataUpdates
	if data != nil && !data.operation.TryLock() {
		if manager != nil {
			manager.gate.Unlock()
		}
		s.notice = "词库更新正在进行，请稍后重启服务"
		return
	}
	s.flushPendingSave()
	previous := s.configSaveTail
	s.restarting = true
	s.refreshRevision++
	restart, loaded, config := s.onRestartService, s.loaded && s.statusErr == "", s.config
	s.background(func() func() {
		if manager != nil {
			defer manager.gate.Unlock()
		}
		if data != nil {
			defer data.operation.Unlock()
		}
		if previous != nil {
			<-previous
		}
		var err error
		if loaded {
			var response Response
			response, err = s.backend.Call(op("set_config", "config", config))
			if err == nil && !response.OK {
				err = fmt.Errorf("%s", response.Error)
			}
		}
		if err == nil {
			err = restart()
		}
		var statusErr error
		if err == nil && data != nil {
			statusErr = data.refresh()
		}
		return func() {
			s.restarting = false
			if err != nil {
				s.statusErr = err.Error()
				s.notice = "重启服务失败：" + err.Error()
				return
			}
			s.statusErr = ""
			s.notice = "服务已重启"
			if statusErr != nil {
				s.notice += "；读取当前词库失败：" + statusErr.Error()
			} else if data != nil {
				s.dataUpdate = data.snapshot()
				status := s.dataUpdate.Status
				s.notice += "；正在使用词库 " + dataVersionLabel(status.Active, status.Bundled)
			}
			s.enhancementChecked = time.Time{}
			s.refresh()
		}
	})
}
