package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

func whaleQueue(q int) bool { return isMayhemQueue(q) || q == 2401 || q == 2402 }
func whaleRoomKey(id string) string {
	if decoded, err := url.PathUnescape(id); err == nil {
		id = decoded
	}
	return strings.Split(id, "@")[0]
}
func whaleSameMode(g whaleGame, q int) bool {
	if !whaleQueue(q) {
		return false
	}
	if g.QueueID == q {
		return true
	}
	// 3270 and 2400 are both used by the Mayhem client. Never mix in ARAM 450.
	return strings.EqualFold(g.GameMode, "KIWI") && (g.QueueID == 0 || (isMayhemQueue(g.QueueID) && isMayhemQueue(q)))
}

type whaleLookup struct {
	row    whaleRow
	status string
	retry  bool
}

var whaleHTTPCode = regexp.MustCompile("-> ([0-9]{3})")

func whaleResult(err error) string {
	if err == nil {
		return "成功"
	}
	if match := whaleHTTPCode.FindStringSubmatch(err.Error()); len(match) > 0 {
		return "HTTP " + match[1]
	}
	if strings.Contains(strings.ToLower(err.Error()), "timeout") || strings.Contains(err.Error(), "deadline exceeded") {
		return "超时"
	}
	return "连接异常"
}

func (c whaleClient) queryHistory(uid string, sid int64, q, last int, self bool) whaleLookup {
	if !whaleID.MatchString(uid) {
		return whaleLookup{status: "身份不可用"}
	}
	pathID := uid
	if self {
		pathID = "current-summoner"
	}
	path := fmt.Sprintf("/lol-match-history/v1/products/lol/%s/matches?begIndex=0&endIndex=%d", pathID, last)
	b, err := c.get(path)
	if err != nil {
		return whaleLookup{status: whaleResult(err), retry: true}
	}
	var page struct {
		Games struct{ Games []json.RawMessage }
	}
	if json.Unmarshal(b, &page) != nil {
		return whaleLookup{status: "战绩格式异常", retry: true}
	}
	if len(page.Games.Games) == 0 {
		return whaleLookup{status: "接口返回空列表", retry: true}
	}
	var games []whaleGame
	skipped, other := 0, 0
	for _, raw := range page.Games.Games {
		var g whaleGame
		if json.Unmarshal(raw, &g) != nil {
			skipped++
			continue
		}
		if !whaleSameMode(g, q) {
			other++
			continue
		}
		// Some native records only include the visible summoner ID.
		for i, v := range g.ParticipantIdentities {
			if sid > 0 && v.Player.SummonerID == sid && v.Player.Puuid == "" {
				g.ParticipantIdentities[i].Player.Puuid = uid
			}
		}
		games = append(games, g)
	}
	row := whaleSummary(games, uid, q)
	status := fmt.Sprintf("返回%d 同模式%d 有效%d", len(page.Games.Games), len(games), row.N)
	if skipped > 0 {
		status += fmt.Sprintf(" 异常%d", skipped)
	}
	if row.N == 0 {
		switch {
		case other == len(page.Games.Games):
			status += " 无海斗"
		case len(games) > 0:
			status += " 身份未匹配或无效局"
		}
	}
	return whaleLookup{row: row, status: status, retry: row.N == 0}
}

func (c whaleClient) lookupSlot(r whaleRoster, i, attempt int) whaleLookup {
	uid, sid := r.Members[i], r.SIDs[i]
	self := r.Self == i+1
	source := "选人"
	if self && (attempt > 0 || uid == "") {
		b, err := c.get("/lol-summoner/v1/current-summoner")
		var me lcuSummoner
		if err == nil && json.Unmarshal(b, &me) == nil && whaleID.MatchString(me.Puuid) {
			uid, sid, source = me.Puuid, me.SummonerID, "本人"
		}
	} else if sid > 0 && (attempt > 0 || uid == "") {
		b, err := c.get(fmt.Sprintf("/lol-summoner/v1/summoners/%d", sid))
		var s lcuSummoner
		if err == nil && json.Unmarshal(b, &s) == nil && s.SummonerID == sid && whaleID.MatchString(s.Puuid) {
			uid, source = s.Puuid, "可见召唤师"
		}
	}
	if uid == "" {
		return whaleLookup{status: "未提供可用身份", retry: self || sid > 0}
	}
	last := 19
	if attempt == 1 {
		last = 99
	}
	res := c.queryHistory(uid, sid, r.Queue, last, source == "本人")
	res.status = source + " " + res.status
	return res
}

func (w *whaleState) note(epoch uint64, status, reason string) {
	w.Lock()
	defer w.Unlock()
	if epoch != w.epoch {
		return
	}
	w.status = status
	w.detail += "\n" + reason
	logf("鲸鲸v3: %s", reason)
}

// Use one current-region session per selection. A slow player never blocks
// a usable report beyond the grace period. Only missing rows use LCU.
func (w *whaleState) collect(epoch uint64, r whaleRoster, c whaleClient) ([]whaleRow, string, bool) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer cancel()
	current := func() bool { w.Lock(); defer w.Unlock(); return w.epoch == epoch }
	var sgp whaleSGPFunc
	if c.region != nil && r.Members != [5]string{} {
		var status string
		sgp, status = c.region()
		logf("鲸鲸v3: 区服查询 %s (%dms)", status, time.Since(start).Milliseconds())
	}
	if !current() {
		return nil, "", false
	}
	type slotResult struct {
		i   int
		res whaleLookup
	}
	done := make(chan slotResult, 5)
	localSlots := make(chan struct{}, 2)
	for i, id := range r.Members {
		go func() {
			var res whaleLookup
			defer func() { done <- slotResult{i, res} }()
			if id == "" && r.SIDs[i] == 0 && r.Self != i+1 {
				res.status = "无可见身份"
				return
			}
			if sgp != nil && id != "" {
				remoteCtx, stop := context.WithTimeout(ctx, 7*time.Second)
				res = sgp(remoteCtx, id, r.Queue)
				stop()
				res.status = "国服 " + res.status
				if res.row.N > 0 {
					return
				}
				logf("鲸鲸v3: %d楼 %s，改查本地 (%dms)", i+1, res.status, time.Since(start).Milliseconds())
			}
			for attempt := 0; attempt < 2; attempt++ {
				if attempt > 0 {
					select {
					case <-ctx.Done():
						return
					case <-time.After(450 * time.Millisecond):
					}
				}
				select {
				case <-ctx.Done():
					return
				case localSlots <- struct{}{}:
				}
				if ctx.Err() != nil || !current() {
					<-localSlots
					return
				}
				res = c.lookupSlot(r, i, attempt)
				<-localSlots
				res.status = "本地 " + res.status
				if !res.retry || res.row.N > 0 {
					return
				}
				logf("鲸鲸v3: %d楼 %s (%dms)", i+1, res.status, time.Since(start).Milliseconds())
			}
		}()
	}
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	rows := make([]whaleRow, 5)
	var status [5]string
	ready, received := 0, 0
	var enough time.Time
loop:
	for received < 5 {
		select {
		case <-ctx.Done():
			break loop
		case <-tick.C:
			if !current() {
				return nil, "", false
			}
			if !enough.IsZero() && time.Since(enough) >= 5*time.Second {
				break loop
			}
		case result := <-done:
			i, x := result.i, result.res
			status[i] = x.status
			rows[i] = x.row
			received++
			if x.row.N > 0 {
				ready++
				if ready == 2 {
					enough = time.Now()
				}
			}
			logf("鲸鲸v3: %d楼 %s (%dms)", i+1, x.status, time.Since(start).Milliseconds())
			w.Lock()
			if w.epoch == epoch {
				w.status = fmt.Sprintf("查询中 · %d/5", ready)
			}
			w.Unlock()
		}
	}
	if !current() {
		return nil, "", false
	}
	var detail []string
	for i, s := range status {
		if s == "" {
			s = "未在等待时限内返回"
			logf("鲸鲸v3: %d楼 %s", i+1, s)
		}
		detail = append(detail, fmt.Sprintf("%d楼 %s", i+1, s))
	}
	return rows, strings.Join(detail, "\n"), true
}
