package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const endHotID = 0x4845
const vkEndKey = 0x23
const wmSharePressed = wmApp + 45

var unregisterEnd = user32.NewProc("UnregisterHotKey")

// Registration and the overlay belong to the tray's Windows thread.
var endUI struct {
	key, test, label uintptr
	lastPress        time.Time
	hwnd             uintptr
	bound, visible   bool
	drawn            uint64
}

type endWatch struct{ hwnd, key, tray uintptr }

var endTarget atomic.Pointer[endWatch]
var endReport struct {
	sync.Mutex
	text  string
	until time.Time
	seq   uint64
}

func endNote(s string) {
	logf("鲸鲸 End: %s", s)
	endReport.Lock()
	endReport.text = s
	endReport.until = time.Now().Add(4 * time.Second)
	endReport.seq++
	endReport.Unlock()
}
func endStatusText() string {
	endReport.Lock()
	defer endReport.Unlock()
	if endReport.text == "" {
		return shareKeyName() + " · 等待进入海克斯对局"
	}
	return shareKeyName() + " · " + endReport.text
}
func elevated(h syscall.Handle) string {
	var token syscall.Token
	if syscall.OpenProcessToken(h, syscall.TOKEN_QUERY, &token) != nil {
		return "未知"
	}
	defer token.Close()
	var val, n uint32
	if syscall.GetTokenInformation(token, syscall.TokenElevation, (*byte)(unsafe.Pointer(&val)), 4, &n) != nil {
		return "未知"
	}
	if val != 0 {
		return "管理员"
	}
	return "普通"
}
func endLevels(hwnd uintptr) (string, string) {
	h, _ := syscall.GetCurrentProcess()
	app := elevated(h)
	var pid uint32
	procGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	p, _, _ := procOpenProcess.Call(0x1000, 0, uintptr(pid))
	if p == 0 {
		return app, "未知"
	}
	defer procCloseHandle.Call(p)
	return app, elevated(syscall.Handle(p))
}
func releaseEndKey() {
	endTarget.Store(nil)
	if endUI.bound {
		unregisterEnd.Call(gui.tray, endHotID)
		endUI.bound = false
	}
	endUI.hwnd = 0
	endUI.key = 0
	hideWin(gui.shareWin, &endUI.visible)
}
func endKeyTick() {
	if endUI.test != 0 {
		if gameIsForeground(endUI.test) {
			if endUI.hwnd != endUI.test {
				bindEnd(endUI.test)
			}
		} else if endUI.hwnd != 0 {
			releaseEndKey()
		}
		return
	}
	reco.Lock()
	active := !reco.devHold && reco.inGame && (recoMayhemLocked() || whaleQueue(reco.queueID))
	reco.Unlock()
	if !active || devFakeGame {
		if endUI.hwnd != 0 {
			releaseEndKey()
		}
		return
	}
	hwnd, x, y, w, h, ok := gameWinNow()
	if !ok || !gameIsForeground(hwnd) {
		if endUI.hwnd != 0 {
			releaseEndKey()
		}
		return
	}
	if endUI.hwnd != hwnd {
		bindEnd(hwnd)
		app, game := endLevels(hwnd)
		logf("鲸鲸 End: 注册=%v 助手=%s 游戏=%s", endUI.bound, app, game)
		switch {
		case app == "普通" && game == "管理员":
			endNote("权限不同，请让游戏与助手使用相同权限")
		case !endUI.bound:
			endNote(shareKeyName() + " 仅使用按键检测")
		default:
			endNote(shareKeyName() + " 每按一次推荐一人 · 先自己再队友")
		}
	}
	if gui.shareWin == 0 {
		return
	}
	endReport.Lock()
	text, until, seq := endReport.text, endReport.until, endReport.seq
	endReport.Unlock()
	if time.Now().After(until) {
		hideWin(gui.shareWin, &endUI.visible)
		return
	}
	if endUI.visible && seq == endUI.drawn {
		return
	}
	size := max(14, min(22, h/80))
	tw, th := textSize(text, size, true)
	cv := newCanvas(tw+32, th+18)
	cv.fillRect(0, 0, float64(cv.w), float64(cv.h), hexc(0x06192b, .94))
	cv.text(16, 9, text, size, true, cGold1)
	if layeredShow(gui.shareWin, cv, x+(w-cv.w)/2, y+h/8, true) {
		endUI.visible = true
		endUI.drawn = seq
	}
}

func shareKeyName() string {
	if lcuAutoGet().ShareF10 {
		return "F10"
	}
	return "End"
}

func bindEnd(hwnd uintptr) {
	releaseEndKey()
	endUI.hwnd = hwnd
	endUI.key = vkEndKey
	if lcuAutoGet().ShareF10 {
		endUI.key = 0x79
	}
	r, _, err := procRegHotKey.Call(gui.tray, endHotID, 0x4000, endUI.key)
	endUI.bound = r != 0
	if !endUI.bound {
		logf("鲸鲸 End: 注册失败 %v", err)
	}
	// A successful registration doesn't guarantee WM_HOTKEY delivery.
	endTarget.Store(&endWatch{hwnd, endUI.key, gui.tray})
	logf("鲸鲸 End: %s 系统热键=%v 同步检测开启 自测=%v", shareKeyName(), endUI.bound, endUI.test != 0)
}

type endEdge struct {
	watch *endWatch
	held  bool
}

func (e *endEdge) pressed(w *endWatch, down bool) bool {
	fire := w != nil && e.watch == w && down && !e.held
	e.watch, e.held = w, down
	return fire
}

func endKeyPollLoop() {
	t := time.NewTicker(8 * time.Millisecond)
	defer t.Stop()
	var edge endEdge
	for range t.C {
		w := endTarget.Load()
		if w == nil || !gameIsForeground(w.hwnd) {
			edge = endEdge{}
			continue
		}
		if edge.pressed(w, shareDown(w.key)) {
			procPostMessageW.Call(w.tray, wmSharePressed, w.hwnd, w.key)
		}
	}
}

func endSignal(hwnd uintptr, source string) {
	if hwnd == 0 || hwnd != endUI.hwnd || !gameIsForeground(hwnd) {
		return
	}
	if time.Since(endUI.lastPress) < 350*time.Millisecond {
		return
	}
	endUI.lastPress = time.Now()
	name := shareKeyName()
	if endUI.test != 0 {
		if hwnd == endUI.test {
			s := "已收到 " + name + "（" + source + "） · 自测通过，未发送消息"
			endNote(s)
			user32.NewProc("SetWindowTextW").Call(endUI.label, uintptr(unsafe.Pointer(utf16p(s))))
		}
		return
	}
	requestEnd(hwnd, name+" "+source)
}

func closeEndTest() {
	if endUI.test != 0 {
		procDestroyWindow.Call(endUI.test)
	}
}

func openEndTest() {
	if endUI.test != 0 {
		procSetForegroundWindow.Call(endUI.test)
		return
	}
	releaseEndKey()
	title := "鲸鲸 · 局内按键自测（不发言）"
	style := uintptr(0x00ca0000) // caption, system menu, minimize
	hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(utf16p("HexKitKeyTest"))), uintptr(unsafe.Pointer(utf16p(title))), style,
		uintptr(max(0, (GetSystemMetrics(0)-540)/2)), uintptr(max(0, (GetSystemMetrics(1)-155)/2)), 540, 155, 0, 0, gui.inst, 0)
	if hwnd == 0 {
		endNote("自测窗口打开失败")
		return
	}
	endUI.test = hwnd
	gui.handlers[hwnd] = func(msg uint32, wp, lp uintptr) (uintptr, bool) {
		switch msg {
		case wmDestroy:
			releaseEndKey()
			delete(gui.handlers, hwnd)
			endUI.test, endUI.label = 0, 0
		case 0x100, 0x104: // Escape closes the test. Only the in-game paths count as success.
			if wp == 27 {
				closeEndTest()
				return 0, true
			}
		}
		return 0, false
	}
	hint := "请按一次 " + shareKeyName() + " 键。测试后关闭此窗口再进游戏。"
	endUI.label, _, _ = procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(utf16p("STATIC"))), uintptr(unsafe.Pointer(utf16p(hint))), 0x50000201, 0, 0, 524, 112, hwnd, 0, gui.inst, 0)
	procShowWindow.Call(hwnd, 5)
	procSetForegroundWindow.Call(hwnd)
	endKeyTick()
}

// Keep the initial ally order across live client refreshes. Only a completed
// input batch advances the cursor. The game does not acknowledge delivery.
type teamRotation struct {
	game  int64
	self  int
	at    float64
	order []int
	done  map[int]bool
}

func (r *teamRotation) plan(game int64, at float64, self int, allies []int, db *recoDB) (int, []string) {
	if r.self != self || (game != 0 && r.game != 0 && game != r.game) || at+5 < r.at {
		*r = teamRotation{self: self, order: []int{self}, done: make(map[int]bool)}
	}
	if game != 0 {
		r.game = game
	}
	r.at = at
	for _, id := range allies {
		if id > 0 && !slices.Contains(r.order, id) {
			r.order = append(r.order, id)
		}
	}
	for pass := 0; pass < 2; pass++ {
		for _, id := range r.order {
			if r.done[id] || (id != self && !slices.Contains(allies, id)) {
				continue
			}
			lines := shareAugLines(db.byID[id], db)
			if len(lines) > 0 {
				return id, lines
			}
		}
		clear(r.done)
	}
	return 0, nil
}

// Keep only the latest generated text per champion. No account information,
// clipboard access, persistent storage or chat transcript.
type reviewedHero struct {
	id   int
	text string
}
type shareReview struct {
	game int64
	rows []reviewedHero
}

func (r *shareReview) record(game int64, id int, lines []string) {
	if r.game != game {
		r.game = game
		r.rows = nil
	}
	for i, row := range r.rows {
		if row.id == id {
			r.rows = slices.Delete(r.rows, i, i+1)
			break
		}
	}
	r.rows = append(r.rows, reviewedHero{id, strings.Join(lines, "\n")})
	if len(r.rows) > 5 {
		r.rows = slices.Delete(r.rows, 0, 1)
	}
}

var recentShares struct {
	sync.Mutex
	shareReview
}

func reviewShares() {
	recentShares.Lock()
	var blocks []string
	for i := len(recentShares.rows) - 1; i >= 0; i-- {
		blocks = append(blocks, recentShares.rows[i].text)
	}
	recentShares.Unlock()
	if len(blocks) == 0 {
		blocks = append(blocks, "还没有生成局内推荐。")
	}
	whaleBox("鲸鲸 · 最近生成的推荐（本机预览，无法确认投递）", strings.Join(blocks, "\n\n"), 0x40)
}

var endRequest struct {
	sync.Mutex
	last     time.Time
	rotation teamRotation
}

func requestEnd(hwnd uintptr, source string) {
	if !endRequest.TryLock() {
		return
	}
	if time.Since(endRequest.last) < 2*time.Second {
		endRequest.Unlock()
		endNote("两次发送请间隔 2 秒")
		return
	}
	logf("鲸鲸 End: 收到%s", source)
	go func() {
		defer endRequest.Unlock()
		reco.Lock()
		id, game, live, age := reco.myChamp, reco.gameID, reco.liveOK, time.Since(reco.liveAt)
		allies, at := slices.Clone(reco.ally), reco.gameTime
		reco.Unlock()
		if !gameIsForeground(hwnd) || hwnd != gameWindow() {
			endNote("窗口已变化，已取消")
			return
		}
		if !live || age >= 6*time.Second || id <= 0 {
			endNote("等待局内英雄数据，请稍后再按 " + shareKeyName())
			return
		}
		app, level := endLevels(hwnd)
		if app == "普通" && level == "管理员" {
			endNote("权限不同，请让游戏与助手使用相同权限")
			return
		}
		ready := func() bool { return shareReady(hwnd, id, game) }
		if !ready() {
			endNote("请松开组合键，确认对局后再试")
			return
		}
		db := curDB()
		if db == nil {
			endNote("推荐库尚未载入")
			return
		}
		rotation := &endRequest.rotation
		target, lines := rotation.plan(game, at, id, allies, db)
		if len(lines) == 0 {
			endNote("己方英雄缺少海克斯胜率")
			return
		}
		name := db.byID[target].Title
		stillOnTeam := func() bool {
			if !ready() {
				return false
			}
			reco.Lock()
			defer reco.Unlock()
			return target == id || slices.Contains(reco.ally, target)
		}
		if lcuAutoGet().ShareNamesOnly {
			lines = shareLinesMode(db.byID[target], db, true)
			if len(lines) == 0 {
				endNote("没有可发送的推荐")
				return
			}
		}
		endRequest.last = time.Now()
		recentShares.Lock()
		recentShares.record(game, target, lines)
		recentShares.Unlock()
		endNote(fmt.Sprintf("%s · 共 %d 条，完成前请勿切屏或打字", name, len(lines)))
		calls := 0
		failed := false
		input := func(s string) bool {
			if !shareKeys(s) {
				failed = true
				return false
			}
			calls++
			return true
		}
		ok := shareBatch(lines, stillOnTeam, input, time.Sleep)
		switch {
		case ok:
			rotation.done[target] = true
			preview := *rotation
			preview.done = maps.Clone(rotation.done)
			next, _ := preview.plan(game, at, id, allies, db)
			endNote(fmt.Sprintf("%s 已输入 %d 条 · 下次 %s", name, len(lines), db.byID[next].Title))
		case failed:
			endNote(fmt.Sprintf("系统未接收第 %d 条输入，请检查权限", calls/3+1))
		default:
			endNote("前台窗口、按键或对局状态变化，已停止")
		}
	}()
}
