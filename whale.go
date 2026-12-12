package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"
)

//go:embed whale.json
var whaleConfig []byte

type whalePair struct{ Opening, Ending string }

var whaleText struct {
	Titles struct{ Ace, High, Mid, Low, Burden string }
	Pairs  []whalePair
}

func init() {
	if err := json.Unmarshal(whaleConfig, &whaleText); err != nil || len(whaleText.Pairs) != 10 {
		panic("鲸鲸文案配置不完整")
	}
}

func whaleFormat(rows []whaleRow, pair whalePair) (string, int) {
	t := whaleText.Titles
	names := []string{t.Ace, t.High, t.Mid, t.Low, t.Burden}
	var rank []int
	for i, row := range rows {
		if row.N > 0 {
			rank = append(rank, i)
		}
	}
	sort.SliceStable(rank, func(i, j int) bool { return rows[rank[i]].Score > rows[rank[j]].Score })
	for i, k := range rank {
		rows[k].Title = names[min(i, 4)]
	}
	lines := []string{pair.Opening}
	for i, row := range rows {
		if row.N == 0 {
			lines = append(lines, fmt.Sprintf("%d楼: 🐋 暂无战绩|胜率--|评分--", i+1))
			continue
		}
		kd := fmt.Sprintf("%.2f", row.KD)
		if row.KD >= 99 {
			kd = "Perfect"
		}
		lines = append(lines, fmt.Sprintf("%d楼: %s|胜率%.1f%%|KD%s|评分%.1f", i+1, row.Title, 100*float64(row.Wins)/float64(row.N), kd, row.Score))
	}
	return strings.Join(append(lines, pair.Ending), "\n"), len(rank)
}

const whaleSessionPath = "/lol-champ-select/v1/session"
const whaleChats = "/lol-chat/v1/conversations"

type whaleSession struct {
	LocalPlayerCellID *int
	GameID            int64
	QueueID           int
	ChatDetails       struct{ MultiUserChatID string }
	MyTeam            []struct {
		Puuid, NameVisibilityType string
		SummonerID                int64
		CellID                    int
	}
}
type whaleRoster struct {
	SIDs    [5]int64
	Self    int // 1-based, zero when the client does not give a local slot
	Game    int64
	Queue   int
	Room    string
	Members [5]string
	Cells   [5]int
}

var whaleID = regexp.MustCompile("^[A-Za-z0-9_-]{1,128}$")

func whaleReadSession(data []byte, fallback int) (whaleRoster, bool) {
	var s whaleSession
	if json.Unmarshal(data, &s) != nil || len(s.MyTeam) != 5 {
		return whaleRoster{}, false
	}
	if s.QueueID == 0 {
		s.QueueID = fallback
	}
	r := whaleRoster{Game: s.GameID, Queue: s.QueueID, Room: s.ChatDetails.MultiUserChatID}
	if !whaleQueue(r.Queue) {
		return r, false
	}
	used := map[string]bool{}
	for i, m := range s.MyTeam {
		r.Cells[i] = m.CellID
		if s.LocalPlayerCellID != nil && *s.LocalPlayerCellID == m.CellID {
			r.Self = i + 1
		}
		if strings.EqualFold(m.NameVisibilityType, "HIDDEN") {
			continue
		}
		if m.SummonerID > 0 {
			r.SIDs[i] = m.SummonerID
		}
		if !whaleID.MatchString(m.Puuid) || used[m.Puuid] {
			continue
		}
		used[m.Puuid] = true
		r.Members[i] = m.Puuid
	}
	return r, true
}

type whaleClient struct {
	get    func(string) ([]byte, error)
	post   func(string, []byte) error
	region func() (whaleSGPFunc, string)
}

func whaleLCU(cli *http.Client, port, token string) whaleClient {
	// Keep control/phase calls fast; history needs a separate deadline on a cold client.
	history := &http.Client{Timeout: 9 * time.Second, Transport: cli.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string) ([]byte, error) {
		if strings.HasPrefix(path, "/lol-match-history/") {
			return lcuGet(history, port, token, path)
		}
		return lcuGet(cli, port, token, path)
	}
	return whaleClient{get: get, region: func() (whaleSGPFunc, string) { return newWhaleSGP(get) }, post: func(path string, b []byte) error { _, err := lcuPost(cli, port, token, path, b); return err }}
}
func (c whaleClient) history(id string, q int) whaleRow {
	return c.queryHistory(id, 0, q, 99, false).row
}

type whaleState struct {
	sync.Mutex
	roster                  whaleRoster
	epoch                   uint64
	previous                int
	message, status, detail string
	attempted               bool
	lastGame                int64
	lastRoom                string
	lastChat                string
}

var whales = whaleState{previous: -1}

func (w *whaleState) clear() {
	w.Lock()
	defer w.Unlock()
	if w.roster.Queue != 0 {
		w.epoch++
		w.roster = whaleRoster{}
		w.message = ""
		w.status = ""
		w.detail = ""
	}
}
func (w *whaleState) label() string { w.Lock(); defer w.Unlock(); return w.status }
func (w *whaleState) poll(data []byte, queue int, c whaleClient) {
	f := lcuAutoGet()
	if f.WhaleOff {
		w.clear()
		return
	}
	r, ok := whaleReadSession(data, queue)
	if !ok {
		w.clear()
		return
	}
	w.Lock()
	defer w.Unlock()
	if w.roster == r {
		return
	}
	// A swap or delayed room metadata refreshes the local report only.
	if w.roster.Queue == 0 || (w.roster.Game != 0 && r.Game != 0 && w.roster.Game != r.Game) {
		w.attempted = (r.Game > 0 && w.lastGame == r.Game) || (r.Room != "" && w.lastRoom == r.Room)
	}
	w.epoch++
	w.roster = r
	w.message = ""
	w.detail = ""
	w.status = "鲸鲸 · 查询中"
	logf("鲸鲸v3: 选人队列=%d 客户端队列=%d 自动发言=%t 有局号=%t 有房间=%t", r.Queue, queue, f.WhaleChat, r.Game > 0, r.Room != "")
	index := 0
	if w.previous >= 0 {
		index = rand.Intn(len(whaleText.Pairs) - 1)
		if index >= w.previous {
			index++
		}
	} else {
		index = rand.Intn(len(whaleText.Pairs))
	}
	w.previous = index
	go w.analyze(w.epoch, r, c, whaleText.Pairs[index], f.WhaleChat)
}
func (w *whaleState) analyze(epoch uint64, r whaleRoster, c whaleClient, pair whalePair, send bool) {
	rows, reasons, ok := w.collect(epoch, r, c)
	if !ok {
		return
	}
	message, count := whaleFormat(rows, pair)
	var counts []string
	for _, row := range rows {
		counts = append(counts, fmt.Sprintf("%d", row.N))
	}
	w.Lock()
	if epoch != w.epoch {
		w.Unlock()
		return
	}
	w.message = message
	w.detail = "各楼有效场次  " + strings.Join(counts, " / ") + "\n" + reasons
	w.status = fmt.Sprintf("鲸鲸评分 %d/5", count)
	if count < 2 {
		w.status = "战绩不足 · 查看"
	}
	eligible := send && count >= 2 && !w.attempted
	if !send {
		w.detail += "\n本轮仅预览。开启全队发言后，从下一次选人开始生效。"
	} else if count < 2 {
		w.detail += "\n不足两人有有效场次，本局不会发言。"
	} else if w.attempted {
		w.detail += "\n本局已尝试发言，不会重复发送。"
	}
	logf("鲸鲸v3: 有效楼层=%d/5 可发送=%t 本局已尝试=%t", count, eligible, w.attempted)
	w.Unlock()
	if !eligible {
		return
	}
	// Retry room discovery, never POST twice on an ambiguous transport failure.
	for i := 0; i < 10; i++ {
		if i != 0 {
			time.Sleep(time.Second)
		}
		w.Lock()
		current := epoch == w.epoch
		w.Unlock()
		if !current {
			return
		}
		room := c.room(r.Room)
		if room == "" {
			continue
		}
		if !c.matches(r) {
			w.note(epoch, "选人未确认", "选人状态或阵容无法确认，取消旧报告。")
			return
		}
		w.Lock()
		f := lcuAutoGet()
		if w.epoch != epoch || w.attempted || w.lastChat == room || f.WhaleOff || !f.WhaleChat {
			w.Unlock()
			return
		}
		w.attempted = true
		w.lastChat = room
		w.lastGame, w.lastRoom = r.Game, r.Room
		w.Unlock()
		body, _ := json.Marshal(map[string]string{"body": message, "type": "chat"})
		err := c.post(whaleChats+"/"+url.PathEscape(room)+"/messages", body)
		logf("鲸鲸v3: 聊天提交=%s", whaleResult(err))
		w.Lock()
		if epoch == w.epoch {
			if err == nil {
				w.status = "鲸鲸 · 已发送"
			} else {
				w.status = "鲸鲸 · 发送失败"
				w.detail += "\n客户端提交结果 " + whaleResult(err) + "，为避免重复不再提交。"
			}
		}
		w.Unlock()
		return
	}
	w.Lock()
	if epoch == w.epoch {
		w.status = "鲸鲸 · 无聊天室"
		w.detail += "\n未找到唯一且匹配的选人聊天室。"
		logf("鲸鲸v3: 等待选人聊天室超时")
	}
	w.Unlock()
}
func (c whaleClient) matches(r whaleRoster) bool {
	b, err := c.get(whaleSessionPath)
	if err != nil {
		return false
	}
	current, ok := whaleReadSession(b, r.Queue)
	if !ok || current != r {
		return false
	}
	phase, err := c.get("/lol-gameflow/v1/gameflow-phase")
	return err == nil && strings.TrimSpace(string(phase)) == `"ChampSelect"`
}
func (c whaleClient) room(expected string) string {
	b, err := c.get(whaleChats)
	var rooms []struct{ ID, Type string }
	if err != nil || json.Unmarshal(b, &rooms) != nil {
		return ""
	}
	var found []string
	for _, room := range rooms {
		if room.Type != "championSelect" || room.ID == "" || strings.ContainsAny(room.ID, "/\\") || room.ID == "." || room.ID == ".." {
			continue
		}
		if expected != "" && whaleRoomKey(room.ID) != whaleRoomKey(expected) {
			continue
		}
		found = append(found, room.ID)
	}
	if len(found) != 1 {
		return ""
	}
	return found[0]
}

func whaleBox(title, body string, flags uintptr) bool {
	result, _, _ := user32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(utf16p(body))), uintptr(unsafe.Pointer(utf16p(title))), flags|0x40000)
	return result == 6
}
func whalePreview() {
	whales.Lock()
	s, detail, status := whales.message, whales.detail, whales.status
	whales.Unlock()
	if s == "" {
		s = "进入海克斯大乱斗选人界面后，自动查询同队列战绩。\n可在托盘开启或关闭全队自动发言。"
	}
	whaleBox("鲸鲸 · 本机预览", strings.Join(slices.DeleteFunc([]string{s, detail, status}, func(s string) bool { return s == "" }), "\n\n"), 0x40)
}
