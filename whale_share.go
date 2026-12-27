package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"
	"unsafe"
)

// The example score row is about 40 half-width columns. Reserve space for font variation.
func shareFits(s string) bool {
	n := 0
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return false
		}
		n++
		if r > 127 {
			n++
		}
	}
	return n > 0 && n <= 37 && !strings.HasPrefix(strings.TrimSpace(s), "/")
}

type sharePick struct {
	name string
	wr   float64
}

var shareColors = []struct{ rarity, label string }{{"prismatic", "棱镜"}, {"gold", "黄金"}, {"silver", "白银"}}

// Retain each database name verbatim. Only break between complete entries.
func shareLineFits(s string) bool {
	if !shareFits(s) {
		return false
	}
	w, _ := textSize(s, 16, false)
	return w <= 312
}

func formatShareColor(title, label string, top []sharePick, namesOnly bool) []string {
	var lines []string
	prefix := label
	if title != "" {
		prefix = title + "-" + label
	}
	line := prefix
	for _, p := range top {
		entry := p.name
		if !namesOnly {
			entry += fmt.Sprintf("%.0f%%", 100*p.wr)
		}
		next := line + "-" + entry
		if !shareLineFits(next) {
			if line == prefix {
				// Use a short champion display name before splitting off a heading.
				if short, _, ok := strings.Cut(title, " · "); ok && short != "" && shareLineFits(short+"-"+label+"-"+entry) {
					line = short + "-" + label + "-" + entry
					continue
				}
				if title == "" || !shareLineFits(title) {
					return nil
				}
				lines = append(lines, title)
			} else {
				lines = append(lines, line)
			}
			next = label + "-" + entry
			if !shareLineFits(next) {
				return nil
			}
		}
		line = next
	}
	if len(top) == 0 {
		return nil
	}
	return append(lines, line)
}

func shareAugLines(c *dbChamp, db *recoDB) []string {
	return shareLinesMode(c, db, false)
}
func shareLinesMode(c *dbChamp, db *recoDB, namesOnly bool) []string {
	if c == nil || db == nil || c.ABase <= 0 || c.Title == "" {
		return nil
	}
	groups := map[string][]sharePick{}
	for id, e := range c.AEst {
		a := db.Augments[id]
		if a == nil || a.Name == "" || !(e[0] > 0 && e[0] <= 1) {
			continue
		}
		_, wr, _ := augEstimate(c, db, id)
		groups[a.Rarity] = append(groups[a.Rarity], sharePick{a.Name, wr})
	}
	var lines []string
	for _, color := range shareColors {
		picks := groups[color.rarity]
		sort.Slice(picks, func(i, j int) bool {
			if picks[i].wr == picks[j].wr {
				return picks[i].name < picks[j].name
			}
			return picks[i].wr > picks[j].wr
		})
		var top []sharePick
		for _, p := range picks {
			if !slices.ContainsFunc(top, func(x sharePick) bool { return x.name == p.name }) {
				top = append(top, p)
			}
			if len(top) == 3 {
				break
			}
		}
		if len(top) == 0 {
			continue
		}
		title := ""
		if len(lines) == 0 {
			title = c.Title
		}
		batch := formatShareColor(title, color.label, top, namesOnly)
		if len(batch) == 0 {
			return nil
		}
		lines = append(lines, batch...)
	}
	return lines
}

func shareBatch(lines []string, ready func() bool, send func(string) bool, wait func(time.Duration)) bool {
	for i, line := range lines {
		if i > 0 {
			for range 20 {
				wait(25 * time.Millisecond)
				if !ready() {
					return false
				}
			}
		}
		if !shareChat(line, ready, send, wait) {
			return false
		}
	}
	return len(lines) > 0
}

type poolReport struct {
	self int
	ids  []int
	text string
}

func poolIDs(self int, bench []benchChamp) []int {
	ids := []int{self}
	for _, b := range bench {
		if b.ID > 0 {
			ids = append(ids, b.ID)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func makePoolReport(self int, bench []benchChamp, db *recoDB) *poolReport {
	if db == nil || self <= 0 {
		return nil
	}
	report := &poolReport{self: self, ids: poolIDs(self, bench)}
	order := slices.Clone(report.ids)
	wr := func(id int) float64 {
		if c := db.byID[id]; c != nil && c.CNWR > 0 && c.CNWR <= 1 {
			return c.CNWR
		}
		return 0
	}
	sort.SliceStable(order, func(i, j int) bool { return wr(order[i]) > wr(order[j]) })
	var lines []string
	line := "全池:"
	for i, id := range order {
		c := db.byID[id]
		entry := fmt.Sprintf("#%d 暂无", id)
		if c != nil && c.Title != "" {
			entry = c.Title
			if c.Tier > 0 {
				entry += fmt.Sprintf("T%d", c.Tier)
			}
			if wr(id) > 0 {
				entry += fmt.Sprintf(" %.1f%%", c.CNWR*100)
			} else {
				entry += " 暂无"
			}
		}
		if !shareFits(entry) {
			return nil
		}
		next := line + "|" + entry
		if i == 0 {
			next = line + entry
		}
		// Leave room for percentage signs and proportional digits.
		if !shareFits(next + "    ") {
			lines = append(lines, line)
			line = entry
		} else {
			line = next
		}
	}
	report.text = strings.Join(append(lines, line), "\n")
	return report
}

// Check both the selected champion and the bench again after resolving chat.
func sharePoolToRoom(cli whaleClient, q int, pool *poolReport) error {
	if pool == nil || pool.text == "" {
		return fmt.Errorf("暂无英雄池")
	}
	read := func() (whaleRoster, bool) {
		b, err := cli.get(whaleSessionPath)
		r, ok := whaleReadSession(b, q)
		var s csSession
		if err != nil || !ok || r.Self == 0 || json.Unmarshal(b, &s) != nil || s.MyTeam[r.Self-1].ChampionID != pool.self {
			return r, false
		}
		return r, slices.Equal(poolIDs(pool.self, sessionBench(&s)), pool.ids)
	}
	r, ok := read()
	if !ok {
		return fmt.Errorf("选人或英雄池已变化，请重新点击")
	}
	room := cli.room(r.Room)
	if room == "" {
		return fmt.Errorf("未找到选人聊天室")
	}
	phase, err := cli.get("/lol-gameflow/v1/gameflow-phase")
	if err != nil || strings.TrimSpace(string(phase)) != `"ChampSelect"` {
		return fmt.Errorf("已离开选人")
	}
	if now, valid := read(); !valid || now != r {
		return fmt.Errorf("选人或英雄池已变化，请重新点击")
	}
	body, _ := json.Marshal(map[string]string{"type": "chat", "body": pool.text})
	if cli.post(whaleChats+"/"+url.PathEscape(room)+"/messages", body) != nil {
		return fmt.Errorf("发送结果未确认")
	}
	return nil
}

var heroShareLock sync.Mutex
var heroShareTime time.Time

func sharePool(q int, pool *poolReport) {
	if *flagDev || !heroShareLock.TryLock() {
		return
	}
	defer heroShareLock.Unlock()
	if time.Since(heroShareTime) < 3*time.Second {
		setPanelMsg("请间隔 3 秒再发送", true)
		return
	}
	heroShareTime = time.Now()
	cli, port, token, err := lcuClient()
	if err != nil {
		setPanelMsg("客户端未连接", true)
		return
	}
	if err = sharePoolToRoom(whaleLCU(cli, port, token), q, pool); err != nil {
		setPanelMsg(err.Error(), true)
		return
	}
	setPanelMsg(fmt.Sprintf("已发送全池胜率，共 %d 位英雄", len(pool.ids)), false)
}

// Win64 INPUT with KEYBDINPUT in its 32-byte union.
type shareInput struct {
	kind, padding       uint32
	vk, scan            uint16
	flags, stamp, align uint32
	extra, tail         uint64
}

var shareSend = user32.NewProc("SendInput")

func shareKeys(text string) bool {
	var keys []shareInput
	pair := func(k shareInput) { keys = append(keys, k); k.flags |= 2; keys = append(keys, k) }
	if text == "" {
		pair(shareInput{kind: 1, scan: 0x1c, flags: 8})
	} else {
		for _, u := range utf16.Encode([]rune(text)) {
			pair(shareInput{kind: 1, scan: u, flags: 4})
		}
	}
	n, _, err := shareSend.Call(uintptr(len(keys)), uintptr(unsafe.Pointer(&keys[0])), unsafe.Sizeof(keys[0]))
	if n != uintptr(len(keys)) {
		logf("鲸鲸 End: SendInput %d/%d err=%v", n, len(keys), err)
	}
	return n == uintptr(len(keys))
}
func shareDown(k uintptr) bool { v, _, _ := procGetAsyncKeyState.Call(k); return v&0x8000 != 0 }
func shareReady(hwnd uintptr, id int, game int64) bool {
	if devFakeGame || !gameIsForeground(hwnd) {
		return false
	}
	for _, k := range []uintptr{13, 16, 17, 18, 27, 91, 92} {
		if shareDown(k) {
			return false
		}
	}
	reco.Lock()
	defer reco.Unlock()
	return !reco.devHold && reco.inGame && reco.liveOK && time.Since(reco.liveAt) < 6*time.Second &&
		reco.myChamp == id && id > 0 && reco.gameID == game && (recoMayhemLocked() || whaleQueue(reco.queueID))
}

func shareChat(line string, ready func() bool, send func(string) bool, wait func(time.Duration)) bool {
	if !shareFits(line) || !ready() || !send("") {
		return false
	}
	wait(150 * time.Millisecond)
	if !ready() || !send(line) {
		return false
	}
	wait(90 * time.Millisecond)
	return ready() && send("")
}
