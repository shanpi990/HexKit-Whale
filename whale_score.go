// Ported from the user's 1122 Sona player-strength-score.ts and features.ts.
// See LICENSE-Sona and WHALE.md. Uses Sona's native LCU history mapping.
package main

import (
	"math"
	"sort"
	"strings"
)

type whaleStats struct {
	Kills, Deaths, Assists, TotalDamageDealtToChampions, GoldEarned, DamageDealtToObjectives, TotalDamageTaken            float64
	TotalMinionsKilled, NeutralMinionsKilled, VisionScore, TurretKills, WardsPlaced, WardsKilled, VisionWardsBoughtInGame float64
	DamageSelfMitigated, TotalHeal                                                                                        float64
	Win, GameEndedInEarlySurrender, TeamEarlySurrendered, HadAfkTeammate                                                  bool
}
type whalePlayer struct {
	SGP                   *whaleSGPPlayer `json:"-"`
	ParticipantID, TeamID int
	Puuid                 string
	Timeline              struct{ Lane string }
	Stats                 whaleStats
}
type whaleGame struct {
	GameID                int64
	GameDuration          float64
	QueueID               int
	GameMode              string
	ParticipantIdentities []struct {
		ParticipantID int
		Player        struct {
			Puuid      string
			SummonerID int64
		}
	}
	Participants []whalePlayer
}
type whaleRow struct {
	N, Wins   int
	KD, Score float64
	Title     string
}

func whaleRatio(a, b float64) float64 {
	if b <= 0 {
		return 0
	}
	return a / b
}
func whaleRange(x, lo, hi float64) float64 { return max(0., min(1., (x-lo)/(hi-lo))) }

// Default lane targets are UNKNOWN for KIWI. An explicit ARAM or lane tag
// uses the corresponding Sona role, just as in inferStrengthRole.
type whaleTarget struct{ dpm, gpm, vision, cs float64 }

var whaleTargets = map[string]whaleTarget{
	"TOP": {650, 420, .75, 7.2}, "JUNGLE": {560, 390, .95, 5.8}, "MIDDLE": {730, 430, .75, 7.4},
	"BOTTOM": {760, 455, .65, 7.8}, "UTILITY": {360, 285, 1.65, 1.3}, "ARAM": {950, 470, .28, 4.2},
}

func (g whaleGame) score(id string) (whaleStats, float64, bool) {
	var p *whalePlayer
	for i := range g.Participants {
		v := &g.Participants[i]
		uid := v.Puuid
		for _, identity := range g.ParticipantIdentities {
			if identity.ParticipantID == v.ParticipantID && identity.Player.Puuid != "" {
				uid = identity.Player.Puuid
				break
			}
		}
		if uid == id && uid != "" {
			p = v
			break
		}
	}
	if p == nil || g.GameDuration <= 0 {
		return whaleStats{}, 0, false
	}
	s := p.Stats
	if s.GameEndedInEarlySurrender || s.TeamEarlySurrendered {
		return s, 0, false
	}
	var team whaleStats
	for _, other := range g.Participants {
		if other.TeamID != p.TeamID {
			continue
		}
		o := other.Stats
		if o.HadAfkTeammate {
			return s, 0, false
		}
		team.Kills += o.Kills
		team.TotalDamageDealtToChampions += o.TotalDamageDealtToChampions
		team.TotalDamageTaken += o.TotalDamageTaken
		team.DamageDealtToObjectives += o.DamageDealtToObjectives
		team.GoldEarned += o.GoldEarned
	}
	role := strings.ToUpper(p.Timeline.Lane)
	if g.GameMode == "ARAM" {
		role = "ARAM"
	}
	switch role {
	case "MID":
		role = "MIDDLE"
	case "BOT":
		role = "BOTTOM"
	case "SUPPORT":
		role = "UTILITY"
	}
	target, ok := whaleTargets[role]
	if !ok {
		target = whaleTarget{620, 395, .75, 6.2}
	}
	m := max(g.GameDuration/60, 1.)
	r := whaleRange
	kd := (s.Kills + s.Assists) / max(s.Deaths, 1.)
	kp := whaleRatio(s.Kills+s.Assists, team.Kills)
	ds := whaleRatio(s.TotalDamageDealtToChampions, team.TotalDamageDealtToChampions)
	taken := whaleRatio(s.TotalDamageTaken, team.TotalDamageTaken)
	dpm, gpm, vpm := s.TotalDamageDealtToChampions/m, s.GoldEarned/m, s.VisionScore/m
	extraWards, extraObjectives, extraUtility := 0., 0., 0.
	if p.SGP != nil {
		ch := p.SGP.Challenges
		if ch.Kda > 0 {
			kd = ch.Kda
		}
		if ch.KillParticipation > 0 {
			kp = ch.KillParticipation
		}
		if ch.TeamDamagePercentage > 0 {
			ds = ch.TeamDamagePercentage
		}
		if ch.DamageTakenOnTeamPercentage > 0 {
			taken = ch.DamageTakenOnTeamPercentage
		}
		if ch.DamagePerMinute > 0 {
			dpm = ch.DamagePerMinute
		}
		if ch.GoldPerMinute > 0 {
			gpm = ch.GoldPerMinute
		}
		if ch.VisionScorePerMinute > 0 {
			vpm = ch.VisionScorePerMinute
		}
		extraWards = .6*ch.WardTakedowns + .4*ch.WardsGuarded
		extraObjectives = .9 * (ch.DragonTakedowns + ch.BaronTakedowns)
		extraUtility = .8*p.SGP.TotalHealsOnTeammates + p.SGP.TotalDamageShieldedOnTeammates
	}
	combat := .38*r(math.Log1p(kd), math.Log1p(1.1), math.Log1p(6.2)) + .42*r(kp, .32, .72) + .2*(1-r(s.Deaths/m, .18, .72))
	win := .18
	if s.Win {
		win = 1
	}
	gs := whaleRatio(s.GoldEarned, team.GoldEarned)
	lo, hi, eff, ward := .1, .29, 1.28, .35
	if role == "ARAM" {
		hi = .26
	}
	if role == "UTILITY" {
		lo, hi, eff, ward = .06, .2, 1.05, .75
	}
	damage := .68*r(ds, lo, hi) + .32*r(dpm, target.dpm*.42, target.dpm)
	economy := .56*r(whaleRatio(ds, gs), .55, eff) + .44*r(gpm, target.gpm*.58, target.gpm)
	obj, share := 230., .32
	if role == "JUNGLE" {
		obj, share = 360, .45
	} else if role == "BOTTOM" {
		obj = 290
	}
	objectives := .38*r(s.DamageDealtToObjectives/m, 20, obj) + .32*r(whaleRatio(s.DamageDealtToObjectives, team.DamageDealtToObjectives), .08, share) + .3*r(s.TurretKills*.45+extraObjectives, 0, 2.2)
	vision := .72*r(vpm, target.vision*.28, target.vision) + .28*r((s.WardsPlaced+s.WardsKilled+s.VisionWardsBoughtInGame*1.5+extraWards)/m, .05, ward)
	pressure, utility := .24, 560.
	if role == "TOP" || role == "UTILITY" {
		pressure, utility = .32, 820
	}
	durability := .46*(1-r(s.Deaths/m, .16, .7)) + .32*r(taken, .08, pressure) + .22*r((s.DamageSelfMitigated+s.TotalHeal*.35+extraUtility)/m, utility*.18, utility)
	farming := r((s.TotalMinionsKilled+s.NeutralMinionsKilled)/m, target.cs*.35, target.cs)
	overall := combat*.26 + win*.12 + damage*.18 + economy*.11 + objectives*.10 + vision*.08 + durability*.09 + farming*.06
	return s, 3 + 13*r(.5+(overall-.5)*1.22, 0, 1), true
}

func whaleAverage(a []float64) float64 {
	sum := 0.
	for _, x := range a {
		sum += x
	}
	return sum / float64(len(a))
}

func whaleStrength(a []float64) float64 {
	n := len(a)
	if n == 0 {
		return 0
	}
	trend, consistency := 50., 50.
	if n >= 8 {
		b := append([]float64(nil), a...)
		sort.Float64s(b)
		percentile := func(f float64) float64 {
			x := float64(n-1) * f
			i := int(x)
			return b[i] + (b[i+1]-b[i])*(x-float64(i))
		}
		lo, hi := percentile(.05), percentile(.95)
		for i, v := range a {
			a[i] = min(hi, max(lo, v))
		}
		trend = max(0., min(100., 50+6.5*(whaleAverage(a[:5])-whaleAverage(a[5:]))))
	}
	var sum, weightSum, variance float64
	avg := whaleAverage(a)
	for i, x := range a {
		w := math.Exp2(-float64(i) / 18)
		sum += x * w
		weightSum += w
		variance += (x - avg) * (x - avg)
	}
	if n > 1 {
		consistency = max(0., 100-14*math.Sqrt(variance/float64(n)))
	}
	confidence := .35 + .65*whaleRange(float64(n), 3, 16)
	return min(16., max(3., 9.5+(sum/weightSum-9.5)*(.57+confidence*.43)+(consistency-50)*.012+(trend-50)*.01))
}

func whaleSummary(games []whaleGame, id string, q int) whaleRow {
	var row whaleRow
	var taken, deaths float64
	var a []float64
	seen := map[int64]bool{}
	sampled := 0
	for _, g := range games {
		if !whaleSameMode(g, q) || (g.GameID != 0 && seen[g.GameID]) {
			continue
		}
		seen[g.GameID] = true
		sampled++
		if sampled > 50 {
			break
		}
		s, x, ok := g.score(id)
		if !ok {
			continue
		}
		if s.Win {
			row.Wins++
		}
		taken += s.Kills + s.Assists
		deaths += s.Deaths
		a = append(a, x)
	}
	row.N = len(a)
	row.KD = taken / max(1., deaths)
	row.Score = whaleStrength(a)
	return row
}
