package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWhaleV3RegionalScoring(t *testing.T) {
	if whaleSGPBase("unknown", "https://hn1-sgp.lol.qq.com.example.net") != "" || whaleSGPBase("", "http://hn1-k8s-bcs-internal.lol.qq.com:28088") != "https://hn1-k8s-sgp.lol.qq.com:21019" {
		t.Fatal("unexpected region mapping")
	}
	input := `{"games":[
 {"json":{"gameId":11,"gameDuration":1010,"queueId":2400,"gameMode":"KIWI","participants":[{"puuid":"other","teamId":100,"kills":12,"assists":2},{"puuid":"sample","teamId":100,"kills":3,"deaths":4,"assists":9,"win":true,"challenges":{"damagePerMinute":400,"teamDamagePercentage":0.4}}]}},
 {"json":{"gameId":12,"gameDuration":1010,"queueId":2400,"gameMode":"KIWI","participants":[{"puuid":"sample","teamId":100,"kills":9,"challenges":{"hadAfkTeammate":1}}]}},
 {"json":{"gameId":13,"gameDuration":1010,"queueId":450,"gameMode":"ARAM","participants":[{"puuid":"sample","teamId":100,"kills":10}]}}
 ]}`
	result := whaleParseSGP(strings.NewReader(input), "sample", 2400)
	if result.row.N != 1 || result.row.KD != 3 || result.row.Wins != 1 || result.row.Score < 3 {
		t.Fatal(result)
	}
}

func TestWhaleV3AllLocalHistoryTimeout(t *testing.T) {
	old := lcuAutoGet()
	defer func() { lcuAuto.Lock(); lcuAuto.lcuAutoFlags = old; lcuAuto.Unlock() }()
	lcuAuto.Lock()
	lcuAuto.lcuAutoFlags = lcuAutoFlags{WhaleChat: true}
	lcuAuto.Unlock()
	session := []byte(`{"queueId":2400,"gameId":55,"chatDetails":{"multiUserChatId":"room@chat"},"myTeam":[{"puuid":"a"},{"puuid":"b"},{"puuid":"c"},{"puuid":"d"},{"puuid":"e"}]}`)
	r, ok := whaleReadSession(session, 2400)
	if !ok {
		t.Fatal("mock roster")
	}
	var history, posts, queries atomic.Int32
	c := whaleClient{get: func(p string) ([]byte, error) {
		switch p {
		case whaleChats:
			return []byte(`[{"id":"room@chat","type":"championSelect"}]`), nil
		case whaleSessionPath:
			return session, nil
		case "/lol-gameflow/v1/gameflow-phase":
			return []byte(`"ChampSelect"`), nil
		}
		history.Add(1)
		return nil, context.DeadlineExceeded
	}, region: func() (whaleSGPFunc, string) {
		return func(_ context.Context, id string, q int) whaleLookup {
			queries.Add(1)
			return whaleLookup{row: whaleRow{N: 50, Wins: 25, KD: 3, Score: 11}, status: "成功"}
		}, "模拟"
	}, post: func(path string, b []byte) error {
		var m struct{ Body, Type string }
		if json.Unmarshal(b, &m) != nil || m.Type != "chat" || strings.Count(m.Body, "胜率50.0%") != 5 || path != whaleChats+"/room@chat/messages" {
			t.Fatal("unexpected submission")
		}
		posts.Add(1)
		return nil
	}}
	w := whaleState{roster: r}
	w.analyze(0, r, c, whaleText.Pairs[0], true)
	if history.Load() != 0 || queries.Load() != 5 || posts.Load() != 1 {
		t.Fatal("incorrect routing")
	}
}

func TestWhaleV3PartialFallback(t *testing.T) {
	var local atomic.Int32
	var r whaleRoster
	r.Queue = 2400
	r.Members = [5]string{"a", "b", "c", "d", "e"}
	c := whaleClient{region: func() (whaleSGPFunc, string) {
		return func(ctx context.Context, id string, q int) whaleLookup {
			if id == "b" {
				return whaleLookup{status: "超时"}
			}
			return whaleLookup{row: whaleRow{N: 45}}
		}, "模拟"
	}, get: func(path string) ([]byte, error) {
		if !strings.Contains(path, "/b/matches") {
			return nil, fmt.Errorf("unexpected path")
		}
		local.Add(1)
		return []byte(`{"games":{"games":[{"queueId":2400,"gameDuration":820,"participants":[{"puuid":"b","teamId":100,"stats":{"kills":3,"deaths":1,"assists":1}}]}]}}`), nil
	}}
	w := whaleState{}
	rows, _, ok := w.collect(0, r, c)
	if !ok || rows[1].N != 1 || local.Load() != 1 {
		t.Fatal("selective fallback failed")
	}
	// Ensure an expired request is never used to generate chat.
	w.epoch = 2
	start := time.Now()
	if _, _, ok := w.collect(1, r, c); ok || time.Since(start) > time.Second {
		t.Fatal("stale results")
	}
}
