// gui.go — 原生界面线程: 托盘图标 + 右键菜单 + 控制面板 + 局内覆盖层, 共用一个消息循环
//
// 不再用浏览器窗口。所有窗口都是分层窗口(UpdateLayeredWindow 逐像素 alpha), 画面由 gui_draw.go 绘制。
package main

import (
	"math"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

var (
	procPostQuitMessage   = user32.NewProc("PostQuitMessage")
	procRegisterWindowMsg = user32.NewProc("RegisterWindowMessageW")
)

const (
	wmTray      = wmApp + 1 // 托盘图标回调
	wmShowPanel = wmApp + 2 // 第二个实例启动时让已运行的实例显示面板
	wmAppExit   = wmApp + 3 // 程序更新成功: 旧版退出(任意线程 PostMessage)
)

var gui struct {
	inst        uintptr
	tray        uintptr // 隐藏的消息窗口(托盘回调 + 定时器)
	panel       uintptr
	itemsWin    uintptr
	augWin      uintptr
	relicWin    uintptr // 小地图血包倒计时
	shareWin    uintptr
	icon        uintptr
	taskbarMsg  uint32
	handlers    map[uintptr]func(msg uint32, wp, lp uintptr) (uintptr, bool)
	ticks       int
	quitting    bool
	balloonNext time.Time
}

var guiWndProc = syscall.NewCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
	if h := gui.handlers[hwnd]; h != nil {
		if r, ok := h(uint32(msg), wp, lp); ok {
			return r
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
})

func guiRegisterClass(name string, cursor uintptr) {
	wc := wndClassEx{WndProc: guiWndProc, Instance: gui.inst, ClassName: utf16p(name), Cursor: cursor, Icon: gui.icon, IconSm: gui.icon}
	wc.Size = uint32(unsafe.Sizeof(wc))
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
}

func guiCreate(class, title string, ex, style uintptr) uintptr {
	h, _, _ := procCreateWindowExW.Call(ex, uintptr(unsafe.Pointer(utf16p(class))), uintptr(unsafe.Pointer(utf16p(title))),
		style, 0, 0, 1, 1, 0, 0, gui.inst, 0)
	return h
}

// guiMain 阻塞运行界面消息循环, 托盘菜单「退出」后返回
func guiMain() {
	runtime.LockOSThread()
	gui.handlers = map[uintptr]func(uint32, uintptr, uintptr) (uintptr, bool){}
	panel.hover, panel.pressed = -1, -1
	gui.inst, _, _ = procGetModuleHandleW.Call(0)
	gui.icon = makeAppIcon(32)
	arrow, _, _ := procLoadCursorW.Call(0, 32512 /*IDC_ARROW*/)
	guiRegisterClass("HexKitTray", arrow)
	guiRegisterClass("HexKitPanel", arrow)
	guiRegisterClass("HexKitOverlay", arrow)
	guiRegisterClass("HexKitKeyTest", arrow)
	r, _, _ := procRegisterWindowMsg.Call(uintptr(unsafe.Pointer(utf16p("TaskbarCreated"))))
	gui.taskbarMsg = uint32(r)

	gui.tray = guiCreate("HexKitTray", "HexKit", wsExToolWindow, wsPopup)
	if gui.tray == 0 {
		logf("gui: 创建托盘窗口失败, 退出")
		return
	}
	gui.handlers[gui.tray] = trayProc
	trayAdd()

	gui.panel = guiCreate("HexKitPanel", "海克斯助手", wsExLayered|wsExToolWindow, wsPopup)

	ovEx := uintptr(wsExLayered | wsExTransparent | wsExTopmost | wsExToolWindow | wsExNoActivate)
	gui.itemsWin = guiCreate("HexKitOverlay", "HexKit Items", ovEx, wsPopup)
	gui.augWin = guiCreate("HexKitOverlay", "HexKit Augments", ovEx, wsPopup)
	gui.relicWin = guiCreate("HexKitOverlay", "HexKit Relics", ovEx, wsPopup)
	gui.shareWin = guiCreate("HexKitOverlay", "HexKit End", ovEx, wsPopup)
	if gui.shareWin != 0 {
		excludeFromCapture(gui.shareWin)
	}
	if !*flagDev { // 截图识别时看不到自己的覆盖层(开发模式保留, 方便截图检查界面)
		excludeFromCapture(gui.itemsWin)
		excludeFromCapture(gui.augWin)
	}
	excludeFromCapture(gui.relicWin) // 血包识别看的就是小地图, 自己的倒计时数字绝不能进截图

	if gui.panel == 0 || gui.itemsWin == 0 || gui.augWin == 0 || gui.relicWin == 0 {
		logf("gui: 创建窗口失败, 退出")
		trayDelete()
		return
	}
	gui.handlers[gui.panel] = panelProc
	if r, _, _ := procSetTimer.Call(gui.tray, 1, 250, 0); r == 0 {
		logf("gui: 定时器创建失败, 退出")
		trayDelete()
		return
	}
	go borderlessLoop()
	defer releaseEndKey()
	logf("gui: 原生界面已启动(托盘图标右键可设置)")
	trayBalloon("海克斯助手已启动", "进入海克斯大乱斗选人后自动显示推荐面板；托盘图标右键可设置。")

	var msg winMsg
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if v := int32(r); v == 0 || v == -1 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	trayDelete()
}

func guiQuit() {
	gui.quitting = true
	procPostQuitMessage.Call(0)
}

// guiTick 每 250ms: 局内覆盖层; 每 500ms: 面板; 每 2s: 强制无边框
func guiTick() {
	gui.ticks++
	if !*flagDev {
		endKeyTick()
	}
	if gui.ticks == 8 {
		appSignalHealthy() // 程序更新后: 界面已经正常跑了 2 秒, 向等着的旧版报到
	}
	augOverlayTick()
	itemsOverlayTick()
	relicOverlayTick()
	if gui.ticks%2 == 0 || panel.lastPhase == "ChampSelect" { // 选人时 250ms 刷一次(换英雄后面板马上跟上)
		panelTick()
	}

}

// ---------- 托盘 ----------

func trayData() notifyIconData {
	var d notifyIconData
	d.CbSize = uint32(unsafe.Sizeof(d))
	d.HWnd = gui.tray
	d.UID = 1
	return d
}

func trayAdd() {
	d := trayData()
	d.UFlags = 1 | 2 | 4 // MESSAGE|ICON|TIP
	d.UCallbackMessage = wmTray
	d.HIcon = gui.icon
	copyUTF16(d.SzTip[:], "HexKit · 鲸鲸评分版 v4.1")
	procShellNotifyIconW.Call(0 /*NIM_ADD*/, uintptr(unsafe.Pointer(&d)))
}

func trayDelete() {
	d := trayData()
	procShellNotifyIconW.Call(2 /*NIM_DELETE*/, uintptr(unsafe.Pointer(&d)))
}

// trayBalloon 右下角气泡提示(同类提示 8 秒内不重复)
func trayBalloon(title, text string) {
	if time.Now().Before(gui.balloonNext) {
		return
	}
	gui.balloonNext = time.Now().Add(8 * time.Second)
	d := trayData()
	d.UFlags = 0x10 // NIF_INFO
	copyUTF16(d.SzInfoTitle[:], title)
	copyUTF16(d.SzInfo[:], text)
	d.DwInfoFlags = 1 // NIIF_INFO
	procShellNotifyIconW.Call(1 /*NIM_MODIFY*/, uintptr(unsafe.Pointer(&d)))
}

// 托盘菜单命令
const (
	cmdPanel = 100 + iota
	cmdItems
	cmdAug
	cmdBorderless
	cmdAccept
	cmdAutoOpen
	cmdReroll
	cmdOpenLoot
	cmdOpenDir
	cmdDBNow
	cmdDBAuto
	cmdWhale
	cmdWhaleOff
	cmdWhaleChat
	cmdShareKey
	cmdShareTest
	cmdReviewShare
	cmdNamesOnly
	cmdRelic
	cmdStyleAuto
	cmdStyleAggr
	cmdStyleBal
	cmdStyleSafe
	cmdRequeue
	cmdQuit
)

func trayProc(msg uint32, wp, lp uintptr) (uintptr, bool) {
	switch {
	case msg == wmHotkey && wp == endHotID:
		if endUI.bound && !*flagDev && lp>>16 == endUI.key {
			endSignal(endUI.hwnd, "系统热键")
		}
		return 0, true
	case msg == wmSharePressed:
		if wp == endUI.hwnd && lp == endUI.key && !*flagDev {
			endSignal(wp, "按键检测")
		}
		return 0, true
	case msg == wmTimer:
		guiTick()
		return 0, true
	case msg == gui.taskbarMsg && gui.taskbarMsg != 0: // 资源管理器重启后补回托盘图标
		trayAdd()
		return 0, true
	case msg == wmShowPanel:
		panelShowManual(true)
		return 0, true
	case msg == wmAppExit:
		dbUpdateStop()
		guiQuit()
		return 0, true
	case msg == wmTray:
		switch uint32(lp) {
		case wmLButtonUp, wmLButtonDbl:
			panelShowManual(!panelVisible())
		case wmRButtonUp:
			trayMenu()
		}
		return 0, true
	}
	return 0, false
}

func trayMenu() {
	f := lcuAutoGet()
	m, _, _ := procCreatePopupMenu.Call()
	add := func(id int, text string, checked bool) {
		flags := uintptr(0)
		if checked {
			flags |= 0x8 // MF_CHECKED
		}
		if id == 0 {
			flags |= 0x1 // MF_GRAYED: 只显示状态
		}
		procAppendMenuW.Call(m, flags, uintptr(id), uintptr(unsafe.Pointer(utf16p(text))))
	}
	sep := func() { procAppendMenuW.Call(m, 0x800, 0, 0) }
	panelText := "显示推荐面板"
	if panelVisible() {
		panelText = "隐藏推荐面板"
	}
	add(cmdPanel, panelText, false)
	add(cmdWhale, "鲸鲸 · 查看本局评分与文案", false)
	add(cmdWhaleOff, "选人自动评分（本机）", !f.WhaleOff)
	add(cmdWhaleChat, "鲸鲸自动发言（全队可见）", f.WhaleChat && !f.WhaleOff)
	sep()
	add(cmdItems, "局内装备推荐(左侧)", !f.NoItems)
	add(cmdAug, "海克斯标注（三选一 / 四选一）", !f.NoOverlay)
	add(cmdRelic, "血包计时(小地图)", !f.NoRelic)
	add(cmdBorderless, "强制无边框(游戏需设为窗口模式)", f.ForceBorderless)
	sep()
	add(0, "出装风格(局内左侧出装)", false)
	add(cmdStyleAuto, "自动: 按你最近的对局判断", f.BuildStyle == "")
	add(cmdStyleAggr, "激进: 操作好, 输出优先", f.BuildStyle == "aggr")
	add(cmdStyleBal, "均衡", f.BuildStyle == "bal")
	add(cmdStyleSafe, "稳健: 多出保命/防御装, 用装备补操作", f.BuildStyle == "safe")
	sep()
	add(cmdAccept, "自动接受对局", f.Accept)
	add(cmdAutoOpen, "对局结束自动开箱", f.AutoOpen)
	add(cmdRequeue, "对局结束自动回房间并开始下一局(单排)", f.AutoRequeue)
	add(cmdReroll, "弱势英雄自动摇骰子", f.Reroll)
	add(cmdOpenLoot, "立即开箱(钥匙碎片+宝箱)", false)
	sep()
	add(0, dbUpdateStatusLine(), false)
	add(cmdDBNow, "立即更新推荐数据", false)
	add(cmdDBAuto, "自动更新推荐数据(每天, 空闲时)", !f.NoAutoUpdate)
	add(0, "鲸鲸版 v4.1 · "+shareKeyName()+" 轮发己方英雄彩、金、银前三", false)
	add(cmdReviewShare, "回看最近五位的推荐文案（仅本机）", false)
	add(cmdNamesOnly, "局内只发名称，按胜率排序", f.ShareNamesOnly)
	add(cmdShareTest, "测试 "+shareKeyName()+" 键（仅本机，不发言）", false)
	add(cmdShareKey, "改用 F10 发送（取消勾选恢复 End）", f.ShareF10)
	add(0, endStatusText(), false)
	sep()
	add(cmdOpenDir, "打开日志 / 截图目录", false)
	add(cmdQuit, "退出", false)
	var pt winPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(gui.tray)
	cmd, _, _ := procTrackPopupMenu.Call(m, 0x100|0x80|0x2 /*RETURNCMD|NONOTIFY|RIGHTBUTTON*/, uintptr(pt.X), uintptr(pt.Y), 0, gui.tray, 0)
	procDestroyMenu.Call(m)
	procPostMessageW.Call(gui.tray, 0, 0, 0)
	setFlag := func(fn func(f *lcuAutoFlags)) {
		lcuAuto.Lock()
		fn(&lcuAuto.lcuAutoFlags)
		lcuAuto.Unlock()
		lcuAutoSave()
	}
	switch int(cmd) {
	case cmdReviewShare:
		go reviewShares()
	case cmdNamesOnly:
		setFlag(func(f *lcuAutoFlags) { f.ShareNamesOnly = !f.ShareNamesOnly })
	case cmdShareTest:
		openEndTest()
	case cmdShareKey:
		closeEndTest()
		releaseEndKey()
		setFlag(func(f *lcuAutoFlags) { f.ShareF10 = !f.ShareF10 })
		panel.sig = ""
		endNote("已切换为 " + shareKeyName())
	case cmdPanel:
		panelShowManual(!panelVisible())
	case cmdItems:
		setFlag(func(f *lcuAutoFlags) { f.NoItems = !f.NoItems })
	case cmdAug:
		setFlag(func(f *lcuAutoFlags) { f.NoOverlay = !f.NoOverlay })
	case cmdRelic:
		setFlag(func(f *lcuAutoFlags) { f.NoRelic = !f.NoRelic })
	case cmdStyleAuto, cmdStyleAggr, cmdStyleBal, cmdStyleSafe:
		v := map[int]string{cmdStyleAuto: "", cmdStyleAggr: "aggr", cmdStyleBal: "bal", cmdStyleSafe: "safe"}[int(cmd)]
		setFlag(func(f *lcuAutoFlags) { f.BuildStyle = v })
	case cmdBorderless:
		on := !f.ForceBorderless
		setFlag(func(f *lcuAutoFlags) { f.ForceBorderless = on })
		go borderlessToggled(on)
	case cmdAccept:
		setFlag(func(f *lcuAutoFlags) { f.Accept = !f.Accept })
	case cmdAutoOpen:
		setFlag(func(f *lcuAutoFlags) { f.AutoOpen = !f.AutoOpen })
	case cmdRequeue:
		setFlag(func(f *lcuAutoFlags) { f.AutoRequeue = !f.AutoRequeue })
	case cmdReroll:
		setFlag(func(f *lcuAutoFlags) { f.Reroll = !f.Reroll })
	case cmdOpenLoot:
		go func() {
			cli, port, token, err := lcuClient()
			if err != nil {
				guiNotify("开箱失败", "客户端未连接")
				return
			}
			n := 0
			for _, r := range lootOpenAll(cli, port, token) {
				if c, ok := r["crafted"].(int); ok {
					n += c
				}
			}
			guiNotify("开箱完成", "共执行 "+itoa(n)+" 次(只合钥匙、开宝箱, 不动精粹/宝石)")
		}()
	case cmdOpenDir:
		_ = exec.Command("explorer.exe", dataDir()).Start()
		_ = exec.Command("explorer.exe", filepath.Dir(logPath())).Start()
	case cmdDBNow:
		go dbUpdateNow()
	case cmdDBAuto:
		setFlag(func(f *lcuAutoFlags) { f.NoAutoUpdate = !f.NoAutoUpdate })
	case cmdWhale:
		go whalePreview()
	case cmdWhaleOff:
		setFlag(func(f *lcuAutoFlags) {
			f.WhaleOff = !f.WhaleOff
			if f.WhaleOff {
				f.WhaleChat = false
			}
		})
		if lcuAutoGet().WhaleOff {
			whales.clear()
		}
	case cmdWhaleChat:
		on := !f.WhaleChat
		if on && !whaleBox("鲸鲸 · 开启全队自动发言？", "开启后，海克斯大乱斗选人时会以你的账号向队伍发送一条含五楼胜率、KD、评分及随机称号的消息。\n包含「小白菜」「纯下饭」等称号。设置会保留到下次启动，可随时在托盘关闭。\n\n确定开启吗？", 0x124) {
			return
		}
		setFlag(func(f *lcuAutoFlags) {
			f.WhaleChat = on
			if on {
				f.WhaleOff = false
			}
		})
	case cmdQuit:
		dbUpdateStop()
		guiQuit()
	}
}

// guiNotify 任意线程可调用的气泡提示
func guiNotify(title, text string) {
	notifyMu <- struct{}{}
	pendingNotes = append(pendingNotes, [2]string{title, text})
	<-notifyMu
}

var (
	notifyMu     = make(chan struct{}, 1)
	pendingNotes [][2]string
)

func flushNotes() {
	notifyMu <- struct{}{}
	notes := pendingNotes
	pendingNotes = nil
	<-notifyMu
	for _, n := range notes {
		gui.balloonNext = time.Time{}
		trayBalloon(n[0], n[1])
	}
}

// makeAppIcon 画一个海克斯风格的图标(深色底 + 金色六边形 + 青色晶体)
func makeAppIcon(size int) uintptr {
	cv := newCanvas(size, size)
	s := float64(size)
	cx, cy := s/2, s/2
	hexPts := func(r float64) [6][2]float64 {
		var p [6][2]float64
		for i := 0; i < 6; i++ {
			a := math.Pi/6 + float64(i)*math.Pi/3
			p[i] = [2]float64{cx + r*math.Cos(a), cy + r*math.Sin(a)}
		}
		return p
	}
	inHex := func(x, y float64, p [6][2]float64) float64 { // 到边的有符号距离(内部为负, 近似)
		d := -1e9
		for i := 0; i < 6; i++ {
			a, b := p[i], p[(i+1)%6]
			nx, ny := b[1]-a[1], a[0]-b[0]
			l := math.Hypot(nx, ny)
			nx, ny = nx/l, ny/l
			dd := (x-a[0])*nx + (y-a[1])*ny
			if cx*nx+cy*ny-(a[0]*nx+a[1]*ny) > 0 { // 法线朝内则反向
				dd = -dd
			}
			d = math.Max(d, dd)
		}
		return d
	}
	outer, inner := hexPts(s*0.48), hexPts(s*0.38)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			if d := inHex(px, py, outer); d < 0.5 {
				cv.put(x, y, cGold2, float32(0.5-d))
			}
			if d := inHex(px, py, inner); d < 0.5 {
				cv.put(x, y, cBlack, float32(0.5-d))
			}
		}
	}
	cv.diamond(cx, cy, s*0.24, cBlue2)
	cv.diamond(cx, cy, s*0.10, cBlue1)
	// 32 位 DIB(非预乘) + 空掩码 → HICON
	hdc, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, hdc)
	var bi bitmapInfoHeader
	bi.Size = int32(unsafe.Sizeof(bi))
	bi.Width, bi.Height, bi.Planes, bi.BitCount = int32(size), int32(-size), 1, 32
	var bits unsafe.Pointer
	color, _, _ := procCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if color == 0 || bits == nil {
		return 0
	}
	raw := unsafe.Slice((*byte)(bits), size*size*4)
	for i := 0; i < size*size; i++ {
		p := cv.px[i*4 : i*4+4]
		a := p[3]
		if a > 0 {
			raw[i*4] = byte(math.Min(255, float64(p[2]/a)*255))
			raw[i*4+1] = byte(math.Min(255, float64(p[1]/a)*255))
			raw[i*4+2] = byte(math.Min(255, float64(p[0]/a)*255))
		}
		raw[i*4+3] = byte(math.Min(255, float64(a)*255))
	}
	mask, _, _ := procCreateBitmap.Call(uintptr(size), uintptr(size), 1, 1, 0)
	ii := iconInfo{FIcon: 1, HbmMask: mask, HbmColor: color}
	h, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	procDeleteObject.Call(mask)
	procDeleteObject.Call(color)
	return h
}
