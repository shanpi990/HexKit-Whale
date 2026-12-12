package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
)

func TestWhaleV2Recovery(t *testing.T) {
	old := lcuAutoGet()
	defer func() { lcuAuto.Lock(); lcuAuto.lcuAutoFlags = old; lcuAuto.Unlock() }()
	lcuAuto.Lock()
	lcuAuto.lcuAutoFlags = lcuAutoFlags{WhaleChat: true}
	lcuAuto.Unlock()
	data := []byte(`{"gameId":509,"queueId":3270,"localPlayerCellId":7,"chatDetails":{"multiUserChatId":"lobby%40chat"},"myTeam":[{"cellId":6,"puuid":"early","summonerId":21},{"cellId":7,"puuid":"tmp"},{"cellId":8,"puuid":"hidden","summonerId":8,"nameVisibilityType":"HIDDEN"},{"cellId":9},{"cellId":10}]}`)
	r, ok := whaleReadSession(data, 2400)
	if !ok {
		t.Fatal("roster")
	}
	raw := []byte(`{"games":{"games":[{"gameDuration":"bad"},{"queueId":2400,"gameMode":"KIWI","gameDuration":840,"participantIdentities":[{"participantId":1,"player":{"summonerId":21}},{"participantId":2,"player":{"puuid":"mine"}}],"participants":[{"participantId":1,"teamId":200,"stats":{"kills":2,"deaths":2,"assists":5,"win":true}},{"participantId":2,"teamId":200,"stats":{"kills":3,"deaths":1,"assists":7,"win":true}}]}]}}`)
	var n, posts atomic.Int32
	c := whaleClient{get: func(p string) ([]byte, error) {
		switch p {
		case whaleSessionPath:
			return data, nil
		case "/lol-gameflow/v1/gameflow-phase":
			return []byte(`"ChampSelect"`), nil
		case "/lol-summoner/v1/current-summoner":
			return []byte(`{"puuid":"mine","summonerId":22}`), nil
		case "/lol-summoner/v1/summoners/21":
			return []byte(`{"puuid":"other","summonerId":21}`), nil
		case whaleChats:
			return []byte(`[{"type":"championSelect","id":"lobby@chat"}]`), nil
		}
		if strings.Contains(p, "early/") || strings.Contains(p, "tmp/") {
			n.Add(1)
			return []byte(`{"games":{"games":[]}}`), nil
		}
		if strings.Contains(p, "other/") || strings.Contains(p, "current-summoner/") {
			return raw, nil
		}
		t.Error("unexpected lookup")
		return nil, fmt.Errorf("unexpected")
	}, post: func(p string, b []byte) error {
		posts.Add(1)
		var msg struct{ Body string }
		if json.Unmarshal(b, &msg) != nil || p != whaleChats+"/lobby@chat/messages" || !strings.Contains(msg.Body, "KD3.50") || !strings.Contains(msg.Body, "KD10.00") || strings.Count(msg.Body, "暂无战绩") != 3 {
			t.Fatal("wrong message")
		}
		return nil
	}}
	w := whaleState{roster: r}
	w.analyze(0, r, c, whaleText.Pairs[0], true)
	if n.Load() != 2 || posts.Load() != 1 || w.status != "鲸鲸 · 已发送" {
		t.Fatal(n.Load(), posts.Load(), w.status)
	}
	if whaleSameMode(whaleGame{QueueID: 450, GameMode: "ARAM"}, 3270) || whaleSameMode(whaleGame{QueueID: 2400, GameMode: "ARAM"}, 3270) {
		t.Fatal("cross-mode leakage")
	}
}
