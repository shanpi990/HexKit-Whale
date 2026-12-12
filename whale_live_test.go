package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"testing"
	"time"
)

// Explicit read-only check, no chat endpoint and no player IDs in output.
func TestWhaleLocalRead(t *testing.T) {
	if os.Getenv("WHALE_READ_SELF") != "1" {
		t.Skip("manual diagnostic")
	}
	cli, port, token, e := lcuClient()
	if e != nil {
		t.Fatal("LCU offline")
	}
	me, e := getCurrentSummoner(cli, port, token)
	if e != nil || !whaleID.MatchString(me.Puuid) {
		t.Fatal("summoner unavailable")
	}
	type member struct {
		Puuid, NameVisibilityType string
		SummonerID                int64
	}
	var flow struct {
		GameData struct {
			TeamOne, TeamTwo []member
			Queue            struct {
				ID       int
				GameMode string
			}
		}
	}
	b, _ := lcuGet(cli, port, token, "/lol-gameflow/v1/session")
	json.Unmarshal(b, &flow)
	q := flow.GameData.Queue.ID
	t.Log("current queue", q, flow.GameData.Queue.GameMode)
	if os.Getenv("WHALE_CHECK_REGION") == "1" {
		if !whaleQueue(q) {
			q = 2400
		}
		fn, status := newWhaleSGP(func(p string) ([]byte, error) { return lcuGet(cli, port, token, p) })
		if fn == nil {
			t.Fatal(status)
		}
		start := time.Now()
		res := fn(context.Background(), me.Puuid, q)
		t.Log("本人同模式区域查询", res.status, time.Since(start))
		if res.row.N == 0 {
			t.Fail()
		}
		return
	}
	if os.Getenv("WHALE_READ_TEAM") == "1" {
		for _, team := range [][]member{flow.GameData.TeamOne, flow.GameData.TeamTwo} {
			mine := false
			for _, m := range team {
				if m.Puuid == me.Puuid || (m.SummonerID > 0 && m.SummonerID == me.SummonerID) {
					mine = true
				}
			}
			if !mine {
				continue
			}
			t.Log("team size", len(team))
			var r whaleRoster
			r.Queue = q
			for i, m := range team {
				if i >= 5 || !whaleID.MatchString(m.Puuid) || m.NameVisibilityType == "HIDDEN" {
					continue
				}
				r.SIDs[i] = m.SummonerID
				r.Members[i] = m.Puuid
				if m.Puuid == me.Puuid {
					r.Self = i + 1
				}
			}
			w := whaleState{roster: r}
			c := whaleLCU(cli, port, token)
			c.post = nil
			rows, _, ok := w.collect(0, r, c)
			if !ok {
				t.Fatal("query cancelled")
			}
			_, count := whaleFormat(rows, whaleText.Pairs[0])
			t.Log("v3 scored slots", count)
			if count < 2 {
				t.Error("insufficient data")
			}
			return
		}
		t.Fatal("no visible allied roster in current phase")
		return
	}
	for _, p := range []struct {
		self bool
		end  int
	}{{false, 99}, {false, 19}, {true, 19}} {
		id := me.Puuid
		if p.self {
			id = "current-summoner"
		}
		start := time.Now()
		b, e := lcuGet(cli, port, token, fmt.Sprintf("/lol-match-history/v1/products/lol/%s/matches?begIndex=0&endIndex=%d", id, p.end))
		if e != nil {
			t.Log("history request", p, "failed", regexp.MustCompile("-> [0-9]+|timeout|deadline exceeded").FindString(e.Error()), time.Since(start))
			continue
		}
		var list struct{ Games struct{ Games []whaleGame } }
		err := json.Unmarshal(b, &list)
		if err != nil {
			if x, ok := err.(*json.UnmarshalTypeError); ok {
				t.Log("type error", x.Field, x.Type, x.Value)
			} else {
				t.Log("parse error", len(b))
			}
			continue
		}
		games := list.Games.Games
		modes := map[string]int{}
		ids, found, one := 0, 0, 0
		for _, g := range games {
			modes[fmt.Sprint(g.QueueID, ":", g.GameMode)]++
			if len(g.Participants) == 1 {
				one++
			}
			for _, v := range g.ParticipantIdentities {
				if v.Player.Puuid != "" {
					ids++
				}
				if v.Player.Puuid == me.Puuid {
					found++
				}
			}
		}
		t.Log("history", p, "ms", time.Since(start).Milliseconds(), "bytes", len(b), "games", len(games), "modes", modes, "identities", ids, "matched", found, "single", one, "v1 valid", whaleSummary(games, me.Puuid, q).N)
	}
}
