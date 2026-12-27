package main

import (
	"os"
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

func TestEndDualDetection(t *testing.T) {
	w := &endWatch{hwnd: 1, key: vkEndKey}
	var poll endEdge
	for i, down := range []bool{true, true, false, true, true, false, true} {
		if poll.pressed(w, down) != (i == 3 || i == 6) {
			t.Fatal("edge", i)
		}
	}
	if poll.pressed(&endWatch{hwnd: 2, key: 0x79}, true) {
		t.Fatal("transition with key held")
	}
	oldUI, oldFake := endUI, devFakeGame
	defer func() { endUI = oldUI; devFakeGame = oldFake }()
	devFakeGame = true
	endUI.hwnd, endUI.test, endUI.key, endUI.bound = 1, 1, vkEndKey, true
	before := endReport.seq
	trayProc(wmSharePressed, 1, 0x79)
	if endReport.seq != before {
		t.Fatal("accepted inactive key")
	}
	trayProc(wmSharePressed, 1, vkEndKey)
	trayProc(wmHotkey, endHotID, vkEndKey<<16)
	if endReport.seq != before+1 || !strings.Contains(endReport.text, "按键检测") {
		t.Fatal("polling or duplicate suppression failed", endReport.text)
	}
	endUI.lastPress = oldUI.lastPress
	trayProc(wmHotkey, endHotID, vkEndKey<<16)
	if endReport.seq != before+2 || !strings.Contains(endReport.text, "系统热键") {
		t.Fatal("hotkey path", endReport.text)
	}
}

// Exercise Windows registration and window dispatch without injecting keyboard events.
func TestWhaleEndWindow(t *testing.T) {
	if os.Getenv("WHALE_END_WINDOW_TEST") != "1" {
		t.Skip("manual Windows desktop check")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	old := gui
	defer func() { gui = old }()
	gui.inst, _, _ = procGetModuleHandleW.Call(0)
	gui.handlers = map[uintptr]func(uint32, uintptr, uintptr) (uintptr, bool){}
	guiRegisterClass("WhaleEndLocalCheck", 0)
	hwnd := guiCreate("WhaleEndLocalCheck", "End check", wsExToolWindow, wsPopup)
	if hwnd == 0 {
		t.Fatal("hidden window")
	}
	defer procDestroyWindow.Call(hwnd)
	app, peer := endLevels(hwnd)
	if app == "未知" || app != peer {
		t.Fatal(app, peer)
	}
	got := false
	gui.handlers[hwnd] = func(msg uint32, wp, lp uintptr) (uintptr, bool) {
		if msg == wmHotkey && wp == endHotID {
			got = true
			return 0, true
		}
		return 0, false
	}
	key := uintptr(vkEndKey)
	if os.Getenv("WHALE_END_WINDOW_TEST_KEY") == "F10" {
		key = 0x79
	}
	if r, _, err := procRegHotKey.Call(hwnd, endHotID, 0x4000, key); r == 0 {
		t.Fatal("key registration", key, err)
	}
	if r, _, err := unregisterEnd.Call(hwnd, endHotID); r == 0 {
		t.Fatal("End release", err)
	}
	if r, _, err := procPostMessageW.Call(hwnd, wmHotkey, endHotID, key<<16); r == 0 {
		t.Fatal(err)
	}
	var m winMsg
	if r, _, err := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), hwnd, wmHotkey, wmHotkey); int32(r) <= 0 {
		t.Fatal(err)
	}
	procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	if !got {
		t.Fatal("missing WM_HOTKEY")
	}
	t.Logf("registered and released VK=%x; synthetic window message dispatched; elevation %s", key, app)
}
