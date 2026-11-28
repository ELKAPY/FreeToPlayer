//go:build windows

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	modAlt      uint32 = 0x0001
	modControl  uint32 = 0x0002
	modShift    uint32 = 0x0004
	modWin      uint32 = 0x0008
	modNoRepeat uint32 = 0x4000

	wmHotkey            uint32 = 0x0312
	wmQuit              uint32 = 0x0012
	wmAppReloadHotkeys  uint32 = 0x8001
)

var (
	hotkeyUser32            = syscall.NewLazyDLL("user32.dll")
	procRegisterHotKey      = hotkeyUser32.NewProc("RegisterHotKey")
	procUnregisterHotKey    = hotkeyUser32.NewProc("UnregisterHotKey")
	procGetMessageW         = hotkeyUser32.NewProc("GetMessageW")
	procPostThreadMessageW  = hotkeyUser32.NewProc("PostThreadMessageW")

	hotkeyKernel32          = syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentThreadId  = hotkeyKernel32.NewProc("GetCurrentThreadId")
)

type winMSG struct {
	HWND    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

type HotkeyBinding struct {
	Action    string `json:"action"`
	Modifiers string `json:"modifiers"`
	Key       string `json:"key"`
	Enabled   bool   `json:"enabled"`
}

var defaultHotkeys = []HotkeyBinding{
	{Action: "play_pause", Modifiers: "ctrl+shift", Key: "Space", Enabled: true},
	{Action: "next", Modifiers: "ctrl+shift", Key: "Right", Enabled: true},
	{Action: "prev", Modifiers: "ctrl+shift", Key: "Left", Enabled: true},
	{Action: "volume_up", Modifiers: "ctrl+shift", Key: "Up", Enabled: true},
	{Action: "volume_down", Modifiers: "ctrl+shift", Key: "Down", Enabled: true},
}

var (
	hotkeysMu       sync.Mutex
	hotkeyBindings  []HotkeyBinding
	hotkeyDataDir   string
	hotkeyThreadID  uint32
	hotkeyRunning   bool
	hotkeyCallback  func(action string)
	hotkeyIDToAction = make(map[int]string)
)

func hotkeysConfigPath(dataDir string) string {
	return filepath.Join(dataDir, "hotkeys.json")
}

func loadHotkeysConfig(dataDir string) []HotkeyBinding {
	p := hotkeysConfigPath(dataDir)
	data, err := os.ReadFile(p)
	if err != nil {
		out := make([]HotkeyBinding, len(defaultHotkeys))
		copy(out, defaultHotkeys)
		return out
	}
	var loaded []HotkeyBinding
	if err := json.Unmarshal(data, &loaded); err != nil || len(loaded) == 0 {
		out := make([]HotkeyBinding, len(defaultHotkeys))
		copy(out, defaultHotkeys)
		return out
	}
	return loaded
}

func saveHotkeysConfig(dataDir string, bindings []HotkeyBinding) error {
	if dataDir == "" {
		return nil
	}
	data, err := json.MarshalIndent(bindings, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(hotkeysConfigPath(dataDir), data, 0644)
}

func parseModifiers(mods string) uint32 {
	var flags uint32 = modNoRepeat
	for _, part := range strings.Split(strings.ToLower(mods), "+") {
		switch strings.TrimSpace(part) {
		case "ctrl", "control":
			flags |= modControl
		case "alt":
			flags |= modAlt
		case "shift":
			flags |= modShift
		case "win", "super", "meta":
			flags |= modWin
		}
	}
	return flags
}

func parseVirtualKey(key string) (uint32, bool) {
	k := strings.TrimSpace(key)
	if len(k) == 1 {
		ch := strings.ToUpper(k)[0]
		if (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
			return uint32(ch), true
		}
	}
	switch strings.ToLower(k) {
	case "space":
		return 0x20, true
	case "left":
		return 0x25, true
	case "up":
		return 0x26, true
	case "right":
		return 0x27, true
	case "down":
		return 0x28, true
	case "enter", "return":
		return 0x0D, true
	case "esc", "escape":
		return 0x1B, true
	case "tab":
		return 0x09, true
	case "backspace":
		return 0x08, true
	case "delete", "del":
		return 0x2E, true
	case "insert", "ins":
		return 0x2D, true
	case "home":
		return 0x24, true
	case "end":
		return 0x23, true
	case "pageup", "pgup":
		return 0x21, true
	case "pagedown", "pgdn":
		return 0x22, true
	case "mediaplaypause":
		return 0xB3, true
	case "medianexttrack":
		return 0xB0, true
	case "mediaprevtrack":
		return 0xB1, true
	case "volumeup":
		return 0xAF, true
	case "volumedown":
		return 0xAE, true
	case "f1":
		return 0x70, true
	case "f2":
		return 0x71, true
	case "f3":
		return 0x72, true
	case "f4":
		return 0x73, true
	case "f5":
		return 0x74, true
	case "f6":
		return 0x75, true
	case "f7":
		return 0x76, true
	case "f8":
		return 0x77, true
	case "f9":
		return 0x78, true
	case "f10":
		return 0x79, true
	case "f11":
		return 0x7A, true
	case "f12":
		return 0x7B, true
	}
	return 0, false
}

func registerAllHotkeysOnThread() {
	hotkeysMu.Lock()
	bindings := make([]HotkeyBinding, len(hotkeyBindings))
	copy(bindings, hotkeyBindings)
	hotkeysMu.Unlock()

	newMap := make(map[int]string)
	for i, b := range bindings {
		if !b.Enabled || b.Action == "" || b.Key == "" {
			continue
		}
		vk, ok := parseVirtualKey(b.Key)
		if !ok {
			continue
		}
		mods := parseModifiers(b.Modifiers)
		id := i + 1
		ret, _, _ := procRegisterHotKey.Call(0, uintptr(id), uintptr(mods), uintptr(vk))
		if ret != 0 {
			newMap[id] = b.Action
		}
	}

	hotkeysMu.Lock()
	hotkeyIDToAction = newMap
	hotkeysMu.Unlock()
}

func unregisterAllHotkeysOnThread() {
	hotkeysMu.Lock()
	ids := make([]int, 0, len(hotkeyIDToAction))
	for id := range hotkeyIDToAction {
		ids = append(ids, id)
	}
	hotkeyIDToAction = make(map[int]string)
	hotkeysMu.Unlock()

	for _, id := range ids {
		_, _, _ = procUnregisterHotKey.Call(0, uintptr(id))
	}
}

func startHotkeys(dataDir string, onHotkey func(action string)) {
	hotkeysMu.Lock()
	if hotkeyRunning {
		hotkeysMu.Unlock()
		return
	}
	hotkeyDataDir = dataDir
	hotkeyBindings = loadHotkeysConfig(dataDir)
	hotkeyCallback = onHotkey
	hotkeyRunning = true
	hotkeysMu.Unlock()

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		tid, _, _ := procGetCurrentThreadId.Call()
		hotkeysMu.Lock()
		hotkeyThreadID = uint32(tid)
		hotkeysMu.Unlock()

		registerAllHotkeysOnThread()
		defer unregisterAllHotkeysOnThread()

		var msg winMSG
		for {
			ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(ret) <= 0 {
				break
			}
			switch msg.Message {
			case wmHotkey:
				id := int(msg.WParam)
				hotkeysMu.Lock()
				action := hotkeyIDToAction[id]
				cb := hotkeyCallback
				hotkeysMu.Unlock()
				if action != "" && cb != nil {
					cb(action)
				}
			case wmAppReloadHotkeys:
				unregisterAllHotkeysOnThread()
				registerAllHotkeysOnThread()
			}
		}

		hotkeysMu.Lock()
		hotkeyRunning = false
		hotkeyThreadID = 0
		hotkeysMu.Unlock()
	}()
}

func stopHotkeys() {
	hotkeysMu.Lock()
	tid := hotkeyThreadID
	running := hotkeyRunning
	hotkeysMu.Unlock()

	if running && tid != 0 {
		_, _, _ = procPostThreadMessageW.Call(uintptr(tid), uintptr(wmQuit), 0, 0)
	}
}

func reloadHotkeys() {
	hotkeysMu.Lock()
	tid := hotkeyThreadID
	running := hotkeyRunning
	hotkeysMu.Unlock()

	if running && tid != 0 {
		_, _, _ = procPostThreadMessageW.Call(uintptr(tid), uintptr(wmAppReloadHotkeys), 0, 0)
	}
}

func (a *API) handleHotkeys(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		hotkeysMu.Lock()
		if len(hotkeyBindings) == 0 {
			hotkeyBindings = loadHotkeysConfig(a.storage.baseDir)
		}
		out := make([]HotkeyBinding, len(hotkeyBindings))
		copy(out, hotkeyBindings)
		hotkeysMu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)

	case http.MethodPost:
		var incoming []HotkeyBinding
		if err := json.NewDecoder(r.Body).Decode(&incoming); err != nil {
			http.Error(w, "Invalid JSON", http.StatusBadRequest)
			return
		}
		if err := saveHotkeysConfig(a.storage.baseDir, incoming); err != nil {
			http.Error(w, "Failed to save hotkeys", http.StatusInternalServerError)
			return
		}

		hotkeysMu.Lock()
		hotkeyBindings = incoming
		hotkeysMu.Unlock()

		reloadHotkeys()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(incoming)

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}
