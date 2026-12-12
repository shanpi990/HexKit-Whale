package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func whaleFixture() []whaleGame {
	var games []whaleGame
	for i := 0; i < 50; i++ {
		g := whaleGame{GameID: int64(i + 1), QueueID: 3270, GameDuration: 1020, GameMode: "KIWI"}
		if i%3 == 0 {
			g.GameMode = "ARAM"
		}
		for j := 0; j < 5; j++ {
			k := float64(i + 3*j)
			p := whalePlayer{Puuid: fmt.Sprintf("p%d", j), TeamID: 100, ParticipantID: j + 1, Stats: whaleStats{
				Win: i%3 == 0, Kills: math.Mod(k, 14), Deaths: math.Mod(k, 10), Assists: 9 + math.Mod(k, 22), DamageDealtToObjectives: 121 * k, DamageSelfMitigated: 494 * k, TotalDamageDealtToChampions: 1600 + 851*k, TotalDamageTaken: 15400 + 42*k, TotalHeal: 999, TotalMinionsKilled: 12 + math.Mod(k, 50), GoldEarned: 7100 + k*60, TurretKills: math.Mod(k, 4),
			}}
			g.Participants = append(g.Participants, p)
		}
		games = append(games, g)
	}
	return games
}
func TestWhaleSonaParity(t *testing.T) {
	// Golden values from the user's unmodified 1122 player-strength-score.ts.
	games := whaleFixture()
	for n, want := range map[int]float64{1: 8.000578968165609, 3: 8.121148821203562, 7: 8.150425880718958, 8: 8.076197655415012, 16: 8.493690729647094, 50: 9.572321312968281} {
		if got := whaleSummary(games[:n], "p0", 3270).Score; math.Abs(got-want) > 1e-8 {
			t.Errorf("%d games: %.12f != %.12f", n, got, want)
		}
	}
	rows := make([]whaleRow, 5)
	for j, want := range []float64{9.572321312968281, 10.420544045446425, 11.37348824646289, 12.33345315940109, 12.804411882066407} {
		rows[j] = whaleSummary(games, fmt.Sprintf("p%d", j), 3270)
		if math.Abs(rows[j].Score-want) > 1e-8 {
			t.Fatalf("floor %d: %v", j+1, rows[j])
		}
	}
	msg, count := whaleFormat(rows, whaleText.Pairs[0])
	if count != 5 || !strings.Contains(msg, "1楼: 🧂 纯下饭|胜率34.0%") || !strings.Contains(msg, "5楼: 🐳 大鲸英") {
		t.Fatal(msg)
	}
	t.Log("\n" + msg)
}
func TestWhaleQueueAndIdentity(t *testing.T) {
	games := whaleFixture()[:4]
	games[0].Participants[0].Stats.TeamEarlySurrendered = true
	games[1].Participants[1].Stats.HadAfkTeammate = true
	games[2].QueueID = 450
	games[3].Participants[0].Stats.Deaths = 0
	row := whaleSummary(games, "p0", 3270)
	if row.N != 1 || row.KD != 15 || row.Wins != 1 {
		t.Fatal(row)
	}
	var native whaleGame
	err := json.Unmarshal([]byte(`{"queueId":2400,"gameDuration":820,"participantIdentities":[{"participantId":2,"player":{"puuid":"abc"}}],"participants":[{"participantId":1,"teamId":100,"stats":{"kills":33}},{"participantId":2,"teamId":100,"stats":{"kills":6,"deaths":4,"assists":3,"win":true}}]}`), &native)
	if err != nil || whaleSummary([]whaleGame{native}, "abc", 2400).KD != 2.25 {
		t.Fatal("wrong player", err)
	}
}
func TestWhaleDelivery(t *testing.T) {
	old := lcuAutoGet()
	defer func() { lcuAuto.Lock(); lcuAuto.lcuAutoFlags = old; lcuAuto.Unlock() }()
	lcuAuto.Lock()
	lcuAuto.lcuAutoFlags = lcuAutoFlags{}
	lcuAuto.Unlock()
	data := []byte(`{"gameId":201,"queueId":3270,"myTeam":[{"puuid":"p0"},{"puuid":"p1"},{"puuid":"p2","nameVisibilityType":"HIDDEN"},{},{}]}`)
	r, ok := whaleReadSession(data, 0)
	if !ok || r.Members[2] != "" {
		t.Fatal("hidden identity")
	}
	if _, ok := whaleReadSession([]byte(strings.Replace(string(data), "3270", "450", 1)), 0); ok {
		t.Fatal("wrong queue")
	}
	history, _ := json.Marshal(map[string]any{"games": map[string]any{"games": whaleFixture()}})
	posts := 0
	phase := `"ChampSelect"`
	rooms := `[{"id":"friends","type":"chat"},{"id":"team","type":"championSelect"}]`
	c := whaleClient{get: func(p string) ([]byte, error) {
		switch p {
		case whaleChats:
			return []byte(rooms), nil
		case whaleSessionPath:
			return data, nil
		case "/lol-gameflow/v1/gameflow-phase":
			return []byte(phase), nil
		}
		return history, nil
	}, post: func(p string, b []byte) error {
		if p != whaleChats+"/team/messages" || !strings.Contains(string(b), "3楼: 🐋 暂无战绩") || !strings.Contains(string(b), `"type":"chat"`) {
			t.Fatal(p, string(b))
		}
		posts++
		return fmt.Errorf("timeout after delivery")
	}}
	w := whaleState{roster: r}
	run := func() { w.analyze(0, r, c, whaleText.Pairs[1], true) }
	run()
	if posts != 0 || w.message == "" {
		t.Fatal("default must be local")
	}
	lcuAuto.Lock()
	lcuAuto.WhaleChat = true
	lcuAuto.Unlock()
	phase = `"GameStart"`
	run()
	phase = `"ChampSelect"`
	data = []byte(strings.Replace(string(data), "201", "202", 1))
	run()
	if posts != 0 {
		t.Fatal("stale delivery")
	}
	data = []byte(strings.Replace(string(data), "202", "201", 1))
	run()
	run()
	if posts != 1 {
		t.Fatal("post once", posts)
	}
	rooms = `[{"id":"team","type":"championSelect"},{"id":"old","type":"championSelect"}]`
	if c.room("") != "" || c.room("team") != "team" {
		t.Fatal("ambiguous room")
	}
}
func TestWhaleSignedBundle(t *testing.T) {
	path := os.Getenv("WHALE_BUNDLE_TEST")
	if path == "" {
		t.Skip("optional local release staging")
	}
	// Staged files must pass the same public key, hash and schema checks as the updater.
	srv := httptest.NewServer(http.FileServer(http.Dir(filepath.Join(path, "signed"))))
	defer srv.Close()
	dest := filepath.Join(path, "verified")
	if err := os.MkdirAll(dest, 0755); err != nil {
		t.Fatal(err)
	}
	code, err := remoteUpdateAny([]string{srv.URL + "/"}, dest, dbTrustedKeys(), t.Logf)
	if err != nil || (code != genOK && code != genLatest) {
		t.Fatal(code, err)
	}
}
