package main

// Current-region SGP adapter following 1122 Sona src/lib/lcu.ts and src/types/sgp.ts.
// Only send the session authorization to an allowlisted Tencent HTTPS endpoint.
// No redirects, no web proxy, no session material or request URLs in logs.
import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type whaleSGPFunc func(context.Context, string, int) whaleLookup

func whaleSGPBase(platform, issuer string) string {
	regions := map[string]string{"hn1": "hn1-k8s", "hn10": "hn10-k8s", "tj100": "tj100", "tj101": "tj101", "nj100": "nj100", "gz100": "gz100", "cq100": "cq100", "bgp2": "bgp2-k8s", "pbe": "pbe", "prepbe": "prepbe"}
	code := strings.TrimPrefix(strings.ToLower(platform), "tencent_")
	if regions[code] == "" {
		u, e := url.Parse(issuer)
		if e != nil || !strings.HasSuffix(strings.ToLower(u.Hostname()), ".lol.qq.com") {
			return ""
		}
		code = strings.Split(strings.Split(strings.ToLower(u.Hostname()), ".")[0], "-")[0]
	}
	host := regions[code]
	if host == "" {
		return ""
	}
	return "https://" + host + "-sgp.lol.qq.com:21019"
}

var whaleRemote = &http.Client{
	Timeout:       10 * time.Second,
	Transport:     &http.Transport{MaxConnsPerHost: 3, MaxIdleConnsPerHost: 3, IdleConnTimeout: 40 * time.Second, TLSHandshakeTimeout: 5 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func newWhaleSGP(get func(string) ([]byte, error)) (whaleSGPFunc, string) {
	var me struct{ PlatformID string }
	if b, e := get("/lol-chat/v1/me"); e == nil {
		_ = json.Unmarshal(b, &me)
	}
	var session struct{ AccessToken, Issuer string }
	b, e := get("/entitlements/v1/token")
	if e != nil || json.Unmarshal(b, &session) != nil || session.AccessToken == "" {
		return nil, "当前会话不可用"
	}
	base := whaleSGPBase(me.PlatformID, session.Issuer)
	if base == "" {
		return nil, "大区不支持"
	}
	return func(ctx context.Context, uid string, q int) whaleLookup {
		if !whaleID.MatchString(uid) || !whaleQueue(q) {
			return whaleLookup{status: "参数不完整"}
		}
		path := fmt.Sprintf("%s/match-history-query/v1/products/lol/player/%s/SUMMARY?startIndex=0&count=50&tag=q_%d", base, uid, q)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		if err != nil {
			return whaleLookup{status: "请求格式异常"}
		}
		req.Header.Set("Authorization", "Bearer "+session.AccessToken)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "HexKit-Whale/3")
		resp, err := whaleRemote.Do(req)
		if err != nil {
			kind := whaleResult(err)
			if strings.Contains(err.Error(), "certificate") {
				kind = "证书验证失败"
			}
			return whaleLookup{status: kind}
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return whaleLookup{status: fmt.Sprintf("HTTP %d", resp.StatusCode)}
		}
		return whaleParseSGP(io.LimitReader(resp.Body, 24<<20), uid, q)
	}, "已就绪"
}

type whaleSGPPlayer struct {
	TotalHealsOnTeammates, TotalDamageShieldedOnTeammates float64
	whaleStats
	TeamID                                           int
	Puuid, TeamPosition, IndividualPosition, Lane    string
	TimePlayed, TurretTakedowns, DetectorWardsPlaced float64
	Challenges                                       struct {
		HadAfkTeammate                                                                                                                      any
		Kda, KillParticipation, TeamDamagePercentage, DamageTakenOnTeamPercentage                                                           float64
		DamagePerMinute, GoldPerMinute, VisionScorePerMinute, BaronTakedowns, DragonTakedowns, TurretTakedowns, WardTakedowns, WardsGuarded float64
	}
}

func whaleParseSGP(rd io.Reader, id string, q int) whaleLookup {
	var list struct{ Games []json.RawMessage }
	if json.NewDecoder(rd).Decode(&list) != nil {
		return whaleLookup{status: "响应格式异常"}
	}
	games := make([]whaleGame, 0, len(list.Games))
	dropped := 0
	for _, raw := range list.Games {
		var entry struct {
			JSON struct {
				GameID       int64
				QueueID      int
				GameMode     string
				GameDuration float64
				Participants []whaleSGPPlayer
			}
		}
		if json.Unmarshal(raw, &entry) != nil {
			dropped++
			continue
		}
		m := entry.JSON
		g := whaleGame{QueueID: m.QueueID, GameMode: m.GameMode, GameDuration: m.GameDuration, GameID: m.GameID}
		if !whaleSameMode(g, q) {
			continue
		}
		for _, p := range m.Participants {
			s := p.whaleStats
			ch := p.Challenges
			if v, ok := ch.HadAfkTeammate.(float64); ok && v > 0 || ch.HadAfkTeammate == true {
				s.HadAfkTeammate = true
			}
			s.VisionWardsBoughtInGame = p.DetectorWardsPlaced
			s.TurretKills = p.TurretTakedowns
			if ch.TurretTakedowns > 0 {
				s.TurretKills = ch.TurretTakedowns
			}
			player := whalePlayer{TeamID: p.TeamID, Puuid: p.Puuid, Stats: s}
			if p.Puuid == id {
				if p.TimePlayed > 0 {
					g.GameDuration = p.TimePlayed
				}
				player.SGP = &p
			}
			for _, lane := range []string{p.TeamPosition, p.IndividualPosition, p.Lane} {
				if lane != "" {
					player.Timeline.Lane = lane
					break
				}
			}
			g.Participants = append(g.Participants, player)
		}
		games = append(games, g)
	}
	row := whaleSummary(games, id, q)
	return whaleLookup{row: row, status: fmt.Sprintf("返回%d 同模式%d 有效%d 异常%d", len(list.Games), len(games), row.N, dropped)}
}
