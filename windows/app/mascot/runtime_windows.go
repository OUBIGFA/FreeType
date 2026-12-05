//go:build windows

package mascot

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
)

const (
	mascotBrowserArgs = "--autoplay-policy=no-user-gesture-required"
	bubbleWidthDIP    = 248
	bubbleHeightDIP   = 220
	bubbleTopPadDIP   = 12
)

// RunOptions configures the dedicated --mascot subprocess.
type RunOptions struct {
	DataDir   string
	ParentPID uint32
	WaitPID   uint32
}

var (
	evInitOnce      sync.Once
	evCatInput      *mygo.Event[CatInput]
	evCatSettings   *mygo.Event[Settings]
	evCatCats       *mygo.Event[[]CustomCat]
	evCatVisibility *mygo.Event[bool]
	evReminderPopup *mygo.Event[string]
)

func initEvents() {
	evInitOnce.Do(func() {
		evCatInput = mygo.NewEvent[CatInput]("cat-input")
		evCatSettings = mygo.NewEvent[Settings]("cat-settings")
		evCatCats = mygo.NewEvent[[]CustomCat]("cat-cats")
		evCatVisibility = mygo.NewEvent[bool]("cat-visibility")
		evReminderPopup = mygo.NewEvent[string]("reminder-bubble")
	})
}

func syncNameSuffix(dataDir string) string {
	clean := strings.ToLower(filepath.Clean(dataDir))
	sum := sha256.Sum256([]byte(clean))
	return hex.EncodeToString(sum[:8])
}

func mascotMutexName(dataDir string) string {
	return `Local\FreeTypeMascotInstance-` + syncNameSuffix(dataDir)
}

func mascotStopEventName(dataDir string) string {
	return `Local\FreeTypeMascotStop-` + syncNameSuffix(dataDir)
}

func acquireSingleMascotMutex(dataDir string, retry bool) (windows.Handle, bool) {
	name, _ := syscall.UTF16PtrFromString(mascotMutexName(dataDir))
	deadline := time.Now().Add(12 * time.Second)
	for {
		handle, _, err := procCreateMutexW.Call(0, 1, uintptr(unsafe.Pointer(name)))
		if handle == 0 {
			return 0, false
		}
		if err == windows.ERROR_ALREADY_EXISTS {
			_ = windows.CloseHandle(windows.Handle(handle))
			if !retry || time.Now().After(deadline) {
				return 0, false
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		return windows.Handle(handle), true
	}
}

func configureWebView2Environment() {
	if strings.TrimSpace(os.Getenv("WEBVIEW2_USER_DATA_FOLDER")) == "" {
		base := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
		if base == "" {
			base = os.TempDir()
		}
		profile := filepath.Join(base, "FreeType", "mascot-webview2")
		_ = os.MkdirAll(profile, 0o755)
		_ = os.Setenv("WEBVIEW2_USER_DATA_FOLDER", profile)
	}
	if strings.TrimSpace(os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS")) == "" {
		_ = os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", mascotBrowserArgs)
	}
}

// RunProcess runs the standalone 3D mascot subprocess (FreeType.exe --mascot).
func RunProcess(opts RunOptions) error {
	if opts.DataDir == "" {
		opts.DataDir = DefaultDataDir()
	}
	if settings, ok := TryLoadSettings(opts.DataDir); !ok || !settings.Enabled {
		return nil
	}
	if err := windows.SetPriorityClass(windows.CurrentProcess(), windows.BELOW_NORMAL_PRIORITY_CLASS); err != nil {
		return err
	}
	if os.Getenv("WEBVIEW2_USER_DATA_FOLDER") == "" {
		if err := os.Setenv("WEBVIEW2_USER_DATA_FOLDER", filepath.Join(opts.DataDir, "webview2")); err != nil {
			return err
		}
	}
	if opts.WaitPID != 0 {
		WaitForProcessExit(opts.WaitPID, 10*time.Second)
	}

	mutex, ok := acquireSingleMascotMutex(opts.DataDir, opts.WaitPID != 0)
	if !ok {
		return nil
	}
	defer windows.CloseHandle(mutex)

	configureWebView2Environment()
	if !mygo.WebViewAvailable() {
		return errors.New("未检测到 Microsoft Edge WebView2 Runtime，无法显示 3D 吉祥物")
	}

	stopName, _ := syscall.UTF16PtrFromString(mascotStopEventName(opts.DataDir))
	stopEventRaw, _, _ := procCreateEventW.Call(0, 1, 0, uintptr(unsafe.Pointer(stopName)))
	stopEvent := windows.Handle(stopEventRaw)
	if stopEvent != 0 {
		procResetEvent.Call(uintptr(stopEvent))
		defer windows.CloseHandle(stopEvent)
	}

	host := newMascotHost(opts.DataDir)
	initEvents()
	mygo.SetFrontend(WebFS())
	mygo.BindAs("Mascot", host)
	mygo.App.OnWindowAllClosed(func() {})

	var listener *RawInputListener
	inputs := make(chan CatInput, 64)
	var overflow atomic.Bool
	stopCh := make(chan struct{})
	var stopOnce sync.Once
	shutdown := func() {
		stopOnce.Do(func() {
			close(stopCh)
			if listener != nil {
				listener.Stop()
			}
			mygo.RunOnMain(func() {
				host.closeReminder()
				if host.win != nil {
					host.win.Destroy()
				}
				mygo.App.Quit()
			})
		})
	}

	mygo.App.WhenReady(func() {
		host.createMainWindow()
		stopFollowing := host.startFollowing(stopCh)
		mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) { stopFollowing() })
		go func() {
			for {
				select {
				case <-stopCh:
					return
				case input := <-inputs:
					if overflow.Swap(false) {
						_ = evCatInput.Emit(host.win, CatInput{Kind: "reset"})
					}
					_ = evCatInput.Emit(host.win, input)
				}
			}
		}()

		listener = StartRawInputListener(
			func(in CatInput) {
				select {
				case inputs <- in:
				default:
					overflow.Store(true)
				}
			},
			func() bool {
				host.mu.Lock()
				defer host.mu.Unlock()
				return host.settings.PrivacyMode
			},
			func() bool {
				settings := host.GetSettings()
				return settings.Visible
			},
			func() (int, int, int, int, bool) {
				x, y, width, height, ok := windowPhysicalRect(host.hwnd.Load())
				padding := int(math.Round(float64(OutlinePadding(host.GetSettings().OutlineWidth)) * windowScaleFactor(host.hwnd.Load())))
				return x + padding, y + padding, width - 2*padding, height - 2*padding, ok
			},
		)

		go host.watchAltKeyLoop(stopCh)
		go func() {
			select {
			case err := <-listener.ready:
				if err != nil {
					fmt.Fprintln(os.Stderr, err)
					shutdown()
				}
			case <-stopCh:
			}
		}()
		go host.watchZOrderLoop(stopCh)
		go host.watchFilesLoop(stopCh, shutdown)
		go watchStopSignals(stopEvent, opts.ParentPID, stopCh, shutdown)
	})

	err := mygo.App.Run()
	stopOnce.Do(func() {
		close(stopCh)
		if listener != nil {
			listener.Stop()
		}
	})
	if err == nil {
		host.mu.Lock()
		err = host.rendererError
		host.mu.Unlock()
	}
	return err
}

func watchStopSignals(stopEvent windows.Handle, parentPID uint32, stopCh <-chan struct{}, shutdown func()) {
	var parentHandle windows.Handle
	if parentPID != 0 {
		if h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, parentPID); err == nil && h != 0 {
			parentHandle = h
			defer windows.CloseHandle(parentHandle)
		}
	}
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			if stopEvent != 0 {
				if r, _ := windows.WaitForSingleObject(stopEvent, 0); r == windows.WAIT_OBJECT_0 {
					shutdown()
					return
				}
			}
			if parentHandle != 0 {
				if r, _ := windows.WaitForSingleObject(parentHandle, 0); r == windows.WAIT_OBJECT_0 {
					shutdown()
					return
				}
			}
		}
	}
}

type mascotHost struct {
	dataDir string

	mu            sync.Mutex
	settings      Settings
	customCats    []CustomCat
	hitRegions    [][4]float64
	reminderText  string
	lastSettingsT fileStamp
	lastCatsT     fileStamp

	win              *mygo.Window
	reminderWin      *mygo.Window
	hwnd             atomic.Uintptr
	isVisible        atomic.Bool
	dragging         atomic.Bool
	candidate        atomic.Uintptr
	following        atomic.Bool
	followAnchor     PlacementRect
	followWork       PlacementRect
	followDPI        float64
	followHiddenAt   time.Time
	followDeadline   time.Time
	followTimer      *time.Timer
	followMotion     followMotion
	followMoving     bool
	followLastFrame  time.Time
	placementChanged chan struct{}
	rendererReady    atomic.Bool
	rendererError    error
}

type fileStamp struct {
	modTime time.Time
	size    int64
}

func defaultHitRegions() [][4]float64 {
	return [][4]float64{
		{0.392, 0.160, 0.216, 0.309},
		{0.369, 0.231, 0.262, 0.499},
		{0.508, 0.474, 0.227, 0.253},
		{0.325, 0.680, 0.428, 0.169},
		{0.248, 0.667, 0.113, 0.145},
	}
}

func newMascotHost(dataDir string) *mascotHost {
	s := LoadSettings(dataDir)
	cats := LoadCustomCats(dataDir)
	h := &mascotHost{
		dataDir:       dataDir,
		settings:      s,
		customCats:    cats,
		hitRegions:    defaultHitRegions(),
		lastSettingsT: readFileStamp(SettingsPath(dataDir)),
		lastCatsT:     readFileStamp(CatsPath(dataDir)),
	}
	h.isVisible.Store(false)
	return h
}

func (h *mascotHost) createMainWindow() {
	h.mu.Lock()
	s := h.settings
	h.mu.Unlock()

	w, ht := DisplayDimensions(s)
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:             "FreeType 吉祥物",
		URL:               "/index.html",
		Width:             w,
		Height:            ht,
		Frameless:         true,
		Transparent:       true,
		AlwaysOnTop:       s.AlwaysOnTop,
		DisableShadow:     true,
		DisableResize:     true,
		DisableMinimize:   true,
		DisableMaximize:   true,
		SkipTaskbar:       true,
		Hidden:            true,
		IgnoreMouseEvents: s.ClickThroughLocked,
		Page:              mygo.PageOptions{DevTools: mygo.DevToolsDisabled},
	})
	h.win = win
	h.hwnd.Store(win.NativeHandle())
	preventActivation(win.NativeHandle())

	// Apply initial position in DIPs (either persisted position clamped to work area, or bottom-right).
	h.placeInitialWindow(s)
	h.applyInputRegionsLocked()
}

func (h *mascotHost) placeInitialWindow(s Settings) {
	if h.win == nil {
		return
	}
	w, ht := DisplayDimensions(s)
	sf := windowScaleFactor(h.hwnd.Load())
	if sf <= 0 {
		sf = 1.0
	}
	if s.X != nil && s.Y != nil {
		padding := int(math.Round(float64(OutlinePadding(s.OutlineWidth)) * sf))
		procSetWindowPos.Call(h.hwnd.Load(), 0, uintptr(*s.X-padding), uintptr(*s.Y-padding), 0, 0, swpNoSize|swpNoActivate|0x0004)
		mx, my, mw, mh, _ := monitorWorkAreaForWindow(h.hwnd.Load())
		pw := int(math.Round(float64(w) * sf))
		ph := int(math.Round(float64(ht) * sf))
		cx := clampInt(*s.X-padding, mx, max(mx, mx+mw-pw))
		cy := clampInt(*s.Y-padding, my, max(my, my+mh-ph))
		h.win.SetPosition(int(math.Round(float64(cx)/sf)), int(math.Round(float64(cy)/sf)))
		return
	}
	h.placeBottomRight(s)
}

func (h *mascotHost) placeBottomRight(settings Settings) {
	if h.win == nil {
		return
	}
	w, ht := DisplayDimensions(settings)
	sf := windowScaleFactor(h.hwnd.Load())
	if sf <= 0 {
		sf = 1.0
	}
	mx, my, mw, mh := primaryMonitorArea()
	pw := int(math.Round(float64(w) * sf))
	ph := int(math.Round(float64(ht) * sf))
	padX := int(math.Round(28 * sf))
	padY := int(math.Round(64 * sf))
	px := mx + mw - pw - padX
	py := my + mh - ph - padY
	h.win.SetPosition(int(math.Round(float64(px)/sf)), int(math.Round(float64(py)/sf)))
}

func (h *mascotHost) resizeAnchoredBottomCenter(previous, next Settings) {
	if h.win == nil {
		return
	}
	newW, newH := DisplayDimensions(next)
	hwnd := h.hwnd.Load()
	oldX, oldY, oldW, oldH, hasOld := windowPhysicalRect(hwnd)
	sf := windowScaleFactor(hwnd)
	if sf <= 0 {
		sf = 1.0
	}
	h.win.SetSize(newW, newH)
	if hasOld {
		newPW := int(math.Round(float64(newW) * sf))
		newPH := int(math.Round(float64(newH) * sf))
		newX := oldX + (oldW-newPW)/2
		paddingChange := int(math.Round(float64(OutlinePadding(next.OutlineWidth)-OutlinePadding(previous.OutlineWidth)) * sf))
		newY := oldY + oldH - newPH + paddingChange
		if ax, ay, aw, ah, ok := monitorWorkAreaForWindow(hwnd); ok {
			newX = clampInt(newX, ax, max(ax, ax+aw-newPW))
			newY = clampInt(newY, ay, max(ay, ay+ah-newPH))
		}
		h.win.SetPosition(int(math.Round(float64(newX)/sf)), int(math.Round(float64(newY)/sf)))
	}
	h.applyInputRegionsLocked()
}

func (h *mascotHost) applyInputRegionsLocked() {
	if h.win == nil {
		return
	}
	h.mu.Lock()
	locked := h.settings.ClickThroughLocked
	regions := append([][4]float64(nil), h.hitRegions...)
	w, ht := WindowDimensions(h.settings.KeyboardLayout, h.settings.Scale)
	padding := OutlinePadding(h.settings.OutlineWidth)
	h.mu.Unlock()

	if locked && !IsAltPressed() {
		h.win.SetIgnoreMouseEvents(true)
		return
	}
	rects := make([]mygo.Rectangle, 0, len(regions))
	for _, r := range regions {
		rects = append(rects, mygo.Rectangle{
			X:      padding + int(math.Floor(r[0]*float64(w))),
			Y:      padding + int(math.Floor(r[1]*float64(ht))),
			Width:  max(1, int(math.Ceil(r[2]*float64(w)))),
			Height: max(1, int(math.Ceil(r[3]*float64(ht)))),
		})
	}
	h.win.SetIgnoreMouseEvents(false)
	h.win.SetInputRegion(rects)
}

func (h *mascotHost) watchAltKeyLoop(stopCh <-chan struct{}) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	lastBypass := false
	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			h.mu.Lock()
			locked := h.settings.ClickThroughLocked
			h.mu.Unlock()
			if !locked || h.win == nil {
				lastBypass = false
				continue
			}
			bypass := IsAltPressed()
			if bypass != lastBypass {
				lastBypass = bypass
				mygo.RunOnMain(func() {
					h.applyInputRegionsLocked()
				})
			}
		}
	}
}

func (h *mascotHost) watchZOrderLoop(stopCh <-chan struct{}) {
	ticker := time.NewTicker(750 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			if !h.isVisible.Load() || h.dragging.Load() || inputWindowVisible() || settingsWindowForeground() {
				continue
			}
			h.mu.Lock()
			onTop := h.settings.AlwaysOnTop
			h.mu.Unlock()
			if !onTop {
				continue
			}
			hwnd := h.hwnd.Load()
			if hwnd == 0 {
				continue
			}
			if isIconic(hwnd) {
				mygo.RunOnMain(func() { restoreIfMinimized(hwnd) })
				continue
			}
			fg, _, _ := procGetForegroundWindow.Call()
			if !isTopmost(hwnd) || windowIsAbove(fg, hwnd) {
				mygo.RunOnMain(func() { reassertTopmost(hwnd) })
			}
		}
	}
}

func (h *mascotHost) watchFilesLoop(stopCh <-chan struct{}, shutdown func()) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			h.checkCatsReload()
			if h.checkSettingsReload() {
				shutdown()
				return
			}
		}
	}
}

func (h *mascotHost) checkCatsReload() {
	stamp := readFileStamp(CatsPath(h.dataDir))
	h.mu.Lock()
	unchanged := stamp == h.lastCatsT
	h.mu.Unlock()
	if unchanged {
		return
	}
	loaded, ok := TryLoadCustomCats(h.dataDir)
	if !ok {
		return
	}
	h.mu.Lock()
	h.lastCatsT = stamp
	h.customCats = loaded
	snapshot := append([]CustomCat(nil), loaded...)
	h.mu.Unlock()
	if h.win != nil {
		_ = evCatCats.Emit(h.win, snapshot)
	}
}

func (h *mascotHost) checkSettingsReload() (shouldStop bool) {
	stamp := readFileStamp(SettingsPath(h.dataDir))
	h.mu.Lock()
	unchanged := stamp == h.lastSettingsT
	h.mu.Unlock()
	if unchanged {
		return false
	}
	disk, ok := TryLoadSettings(h.dataDir)
	if !ok {
		return false
	}
	if !disk.Enabled {
		return true
	}

	h.mu.Lock()
	h.lastSettingsT = stamp
	prev := h.settings
	// If the settings file explicitly cleared X/Y (reset position), honour it; otherwise keep live drag coords.
	resetPos := disk.X == nil && disk.Y == nil && (prev.X != nil || prev.Y != nil)
	// Fallback to tuxedo if coat was deleted.
	if !IsBuiltinCoat(disk.Coat) {
		found := false
		for _, c := range h.customCats {
			if c.ID == disk.Coat {
				found = true
				break
			}
		}
		if !found {
			disk.Coat = "tuxedo"
		}
	}
	h.settings = disk
	h.mu.Unlock()

	mygo.RunOnMain(func() {
		if h.win == nil {
			return
		}
		if disk.AlwaysOnTop != prev.AlwaysOnTop {
			h.win.SetAlwaysOnTop(disk.AlwaysOnTop)
		}
		if math.Abs(disk.Scale-prev.Scale) > 0.0005 || disk.KeyboardLayout != prev.KeyboardLayout || OutlinePadding(disk.OutlineWidth) != OutlinePadding(prev.OutlineWidth) {
			h.stopFollowMotion()
			h.resizeAnchoredBottomCenter(prev, disk)
		}
		if resetPos {
			if !h.following.Load() {
				h.placeBottomRight(disk)
			}
		}
		if disk.ClickThroughLocked != prev.ClickThroughLocked {
			h.applyInputRegionsLocked()
		}
		_ = evCatSettings.Emit(h.win, disk)
		h.applyPlacement()
	})
	return false
}

// --- Bound methods exposed to web/pet.js and web/reminder.js via Mascot.<Method> ---

func (h *mascotHost) GetSettings() Settings {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.settings
}

func (h *mascotHost) GetCustomCats() []CustomCat {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]CustomCat(nil), h.customCats...)
}

func (h *mascotHost) GetImageSource(name string) (string, error) {
	return ImageSource(h.dataDir, name)
}

func (h *mascotHost) RendererFailed(message string) {
	h.mu.Lock()
	h.rendererError = fmt.Errorf("吉祥物加载失败：%s", message)
	h.mu.Unlock()
	mygo.App.Quit()
}

func (h *mascotHost) Ready() {
	mygo.RunOnMain(func() {
		h.rendererReady.Store(true)
		preventActivation(h.hwnd.Load())
		h.applyInputRegionsLocked()
		h.applyPlacement()
		_ = evCatVisibility.Emit(h.win, h.isVisible.Load())
	})
}

func (h *mascotHost) SetHitRegions(regions [][4]float64) {
	sanitized := make([][4]float64, 0, min(len(regions), 8))
	for i, r := range regions {
		if i >= 8 {
			break
		}
		x := clampFloat(r[0], 0, 1, 0)
		y := clampFloat(r[1], 0, 1, 0)
		w := clampFloat(r[2], 0, 1-x, 0)
		ht := clampFloat(r[3], 0, 1-y, 0)
		if w > 0.001 && ht > 0.001 {
			sanitized = append(sanitized, [4]float64{x, y, w, ht})
		}
	}
	if len(sanitized) == 0 {
		sanitized = defaultHitRegions()
	}
	h.mu.Lock()
	h.hitRegions = sanitized
	h.mu.Unlock()
	mygo.RunOnMain(func() {
		h.applyInputRegionsLocked()
	})
}

func (h *mascotHost) StartDrag() {
	hwnd := h.hwnd.Load()
	if hwnd == 0 {
		return
	}
	h.dragging.Store(true)
	mygo.RunOnMain(func() {
		h.stopFollowMotion()
		procReleaseCapture.Call()
		procSendMessageW.Call(hwnd, wmNCLButtonDown, htCaption, 0)
		if x, y, _, _, ok := windowPhysicalRect(hwnd); ok {
			if err := h.saveDraggedPosition(x, y); err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
		}
	})
	h.checkSettingsReload()
	h.dragging.Store(false)
	mygo.RunOnMain(h.applyPlacement)
}

func (h *mascotHost) OpenSettings() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(exe, "--open-mascot-settings")
	_ = cmd.Start()
}

func (h *mascotHost) ShowReminderBubble(text string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return
	}
	h.mu.Lock()
	h.reminderText = trimmed
	h.mu.Unlock()

	mygo.RunOnMain(func() {
		if h.reminderWin != nil && !h.reminderWin.IsDestroyed() {
			_ = evReminderPopup.Emit(h.reminderWin, trimmed)
			return
		}
		h.reminderWin = mygo.NewWindow(mygo.WindowOptions{
			Title:             "FreeType 吉祥物提醒",
			URL:               "/reminder.html",
			Width:             bubbleWidthDIP,
			Height:            bubbleHeightDIP,
			Frameless:         true,
			Transparent:       true,
			AlwaysOnTop:       true,
			DisableShadow:     true,
			DisableResize:     true,
			SkipTaskbar:       true,
			IgnoreMouseEvents: true,
			Hidden:            true,
			Page:              mygo.PageOptions{DevTools: mygo.DevToolsDisabled},
		})
		preventActivation(h.reminderWin.NativeHandle())
	})
}

func (h *mascotHost) GetReminderText() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reminderText
}

func (h *mascotHost) ShowReminderBubbleReady(cardHeight float64) {
	mygo.RunOnMain(func() {
		if h.reminderWin == nil || h.reminderWin.IsDestroyed() {
			return
		}
		h.reminderWin.SetSize(bubbleWidthDIP, int(math.Ceil(cardHeight))+32)
		preventActivation(h.reminderWin.NativeHandle())
		hwnd := h.hwnd.Load()
		petX, petY, petW, petH, ok := windowPhysicalRect(hwnd)
		if ok {
			sf := windowScaleFactor(hwnd)
			if sf <= 0 {
				sf = 1.0
			}
			bw := int(math.Round(bubbleWidthDIP * sf))
			ch := int(math.Round(cardHeight * sf))
			gap := int(math.Round(8 * sf))
			pad := int(math.Round(bubbleTopPadDIP * sf))
			x := petX + (petW-bw)/2
			cardTop := petY - gap - ch
			if ax, ay, aw, ah, hasWork := monitorWorkAreaForWindow(hwnd); hasWork {
				if cardTop < ay {
					cardTop = petY + petH + gap
				}
				x = clampInt(x, ax, max(ax, ax+aw-bw))
				cardTop = clampInt(cardTop, ay, max(ay, ay+ah-ch))
			}
			y := cardTop - pad
			h.reminderWin.SetPosition(int(math.Round(float64(x)/sf)), int(math.Round(float64(y)/sf)))
		}
		h.reminderWin.SetIgnoreMouseEvents(true)
		h.reminderWin.ShowInactive()
	})
}

func (h *mascotHost) CloseReminderBubble() {
	mygo.RunOnMain(func() {
		h.closeReminder()
	})
}

func (h *mascotHost) closeReminder() {
	if h.reminderWin != nil && !h.reminderWin.IsDestroyed() {
		h.reminderWin.Destroy()
	}
	h.reminderWin = nil
}

func readFileStamp(path string) fileStamp {
	info, err := os.Stat(path)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{modTime: info.ModTime(), size: info.Size()}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// SignalStop notifies any running mascot process for dataDir to exit cleanly.
func SignalStop(dataDir string) {
	const eventModifyState = 0x0002
	name, _ := syscall.UTF16PtrFromString(mascotStopEventName(dataDir))
	h, _, _ := procOpenEventW.Call(eventModifyState, 0, uintptr(unsafe.Pointer(name)))
	if h != 0 {
		procSetEvent.Call(h)
		_ = windows.CloseHandle(windows.Handle(h))
	}
}

// IsRunning reports whether a mascot subprocess currently holds the single-instance mutex.
func IsRunning(dataDir string) bool {
	name, _ := syscall.UTF16PtrFromString(mascotMutexName(dataDir))
	h, _, err := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return false
	}
	_ = windows.CloseHandle(windows.Handle(h))
	return err == windows.ERROR_ALREADY_EXISTS
}

// ErrMascotDisabled is returned when a launch is attempted while disabled.
var ErrMascotDisabled = fmt.Errorf("吉祥物未启用")
