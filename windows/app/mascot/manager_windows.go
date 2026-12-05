//go:build windows

package mascot

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// RuntimeStatus summarizes the mascot subprocess state for the settings page.
type RuntimeStatus struct {
	Running          bool
	Elevated         bool
	WebViewAvailable bool
	Error            string
}

// Manager owns the lifecycle of the optional FreeType.exe --mascot subprocess.
// When the mascot is disabled, zero processes, WebView2 runtimes, or hooks exist.
type Manager struct {
	dataDir   string
	mu        sync.Mutex
	cmd       *exec.Cmd
	done      chan struct{}
	operation sync.Mutex
	elevated  bool
	lastErr   string
	onChange  func(RuntimeStatus)
}

func NewManager(dataDir string, onChange func(RuntimeStatus)) *Manager {
	if dataDir == "" {
		dataDir = DefaultDataDir()
	}
	return &Manager{dataDir: dataDir, onChange: onChange}
}

func (m *Manager) DataDir() string { return m.dataDir }

func (m *Manager) Status() RuntimeStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	running := m.isRunningLocked()
	return RuntimeStatus{
		Running:          running,
		Elevated:         running && m.elevated,
		WebViewAvailable: mygo.WebViewAvailable(),
		Error:            m.lastErr,
	}
}

func (m *Manager) isRunningLocked() bool {
	if m.cmd != nil && m.cmd.Process != nil {
		return true
	}
	return IsRunning(m.dataDir)
}

func (m *Manager) notify() {
	if m.onChange != nil {
		m.onChange(m.Status())
	}
}

// Sync reconciles the running mascot subprocess with settings.Enabled and settings.RunAsAdmin.
func (m *Manager) Sync(settings Settings) {
	m.operation.Lock()
	defer m.operation.Unlock()
	settings = LoadSettings(m.dataDir)
	if !settings.Enabled {
		m.stop()
		return
	}
	m.mu.Lock()
	alreadyRunning := m.isRunningLocked()
	m.mu.Unlock()
	if alreadyRunning {
		return
	}
	_ = m.start(settings.RunAsAdmin, 0)
}

// RestartAsAdmin stops the current mascot subprocess and relaunches it elevated via UAC.
func (m *Manager) RestartAsAdmin() error {
	m.operation.Lock()
	defer m.operation.Unlock()
	m.mu.Lock()
	var oldPID uint32
	if m.cmd != nil && m.cmd.Process != nil {
		oldPID = uint32(m.cmd.Process.Pid)
	}
	m.mu.Unlock()
	if oldPID == 0 {
		return fmt.Errorf("当前吉祥物进程无法进行管理员重启；请关闭后重新启用")
	}
	if err := m.start(true, oldPID); err != nil {
		return err
	}
	SignalStop(m.dataDir)
	return nil
}

func (m *Manager) start(asAdmin bool, waitPID uint32) error {
	if !mygo.WebViewAvailable() {
		m.mu.Lock()
		m.lastErr = "未检测到 Microsoft Edge WebView2 Runtime，请安装后重新启用吉祥物"
		m.mu.Unlock()
		m.notify()
		return fmt.Errorf("%s", m.lastErr)
	}
	exe, err := os.Executable()
	if err != nil {
		m.mu.Lock()
		m.lastErr = fmt.Sprintf("无法定位 FreeType 程序路径：%v", err)
		m.mu.Unlock()
		m.notify()
		return err
	}
	args := []string{
		"--mascot",
		"--data-dir", m.dataDir,
		"--parent-pid", strconv.Itoa(os.Getpid()),
	}
	if waitPID != 0 {
		args = append(args, "--wait-pid", strconv.FormatUint(uint64(waitPID), 10))
	}

	if asAdmin {
		if err := LaunchElevated(exe, args); err != nil {
			m.mu.Lock()
			m.lastErr = err.Error()
			m.mu.Unlock()
			m.notify()
			return err
		}
		m.mu.Lock()
		m.cmd = nil
		m.elevated = true
		m.lastErr = ""
		m.mu.Unlock()
		m.notify()
		return nil
	}

	cmd := exec.Command(exe, args...)
	if err := cmd.Start(); err != nil {
		m.mu.Lock()
		m.lastErr = fmt.Sprintf("启动吉祥物进程失败：%v", err)
		m.mu.Unlock()
		m.notify()
		return err
	}
	m.mu.Lock()
	m.cmd = cmd
	done := make(chan struct{})
	m.done = done
	m.elevated = false
	m.lastErr = ""
	m.mu.Unlock()
	m.notify()

	go func(started *exec.Cmd) {
		err := started.Wait()
		close(done)
		m.mu.Lock()
		if m.cmd == started {
			m.cmd = nil
			m.elevated = false
			if err != nil && LoadSettings(m.dataDir).Enabled {
				m.lastErr = fmt.Sprintf("吉祥物进程意外退出：%v", err)
			}
		}
		m.mu.Unlock()
		m.notify()
	}(cmd)
	return nil
}

// Stop signals the mascot subprocess to exit cleanly and releases all resources.
func (m *Manager) Stop() {
	m.operation.Lock()
	defer m.operation.Unlock()
	m.stop()
}

func (m *Manager) stop() {
	SignalStop(m.dataDir)
	m.mu.Lock()
	cmd := m.cmd
	done := m.done
	m.cmd = nil
	m.done = nil
	m.elevated = false
	m.lastErr = ""
	m.mu.Unlock()

	if cmd != nil && cmd.Process != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			_ = cmd.Process.Kill()
		}
	}
	m.notify()
}
