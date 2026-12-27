package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestShareDB(t *testing.T) {
	b, err := recoAssets.ReadFile("reco_db.json")
	if path := os.Getenv("WHALE_TEST_DB"); path != "" {
		b, err = os.ReadFile(path)
	}
	var d recoDB
	if err != nil || json.Unmarshal(b, &d) != nil {
		t.Fatal("database")
	}
	sanitizeDB(&d)
	finishDB(&d, "test")
	var rot teamRotation
	allies := []int{79, 157, 126, 223, 79, 68, 0}
	for step, want := range []int{68, 79, 157, 126, 223, 68, 79} {
		id, lines := rot.plan(101, float64(step*5), 68, allies, &d)
		if id != want || len(lines) < 3 {
			t.Fatalf("step %d: want %d, got %d %v", step, want, id, lines)
		}
		if again, _ := rot.plan(101, float64(step*5), 68, allies, &d); again != want {
			t.Fatal("failed input skipped")
		}
		rot.done[id] = true
		slices.Reverse(allies)
	}
	if id, _ := rot.plan(102, 60, 68, allies, &d); id != 68 {
		t.Fatal("new game", id)
	}
	if id, _ := rot.plan(102, 61, 68, nil, &d); id != 68 {
		t.Fatal("single", id)
	}
	rot.done[68] = true
	if id, _ := rot.plan(102, 62, 68, []int{126}, &d); id != 126 {
		t.Fatal("missing ally", id)
	}
	if id, _ := rot.plan(102, 0, 68, allies, &d); id != 68 {
		t.Fatal("time reset", id)
	}
	ref, _ := textSize("1楼: 🍚 白米饭|胜率52.0%|KD3.74|评分10.2", 16, false)
	maxPool := 0
	var ids []int
	for id := range d.byID {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for i, id := range ids {
		bench := []benchChamp{}
		for off := 1; off <= 10; off++ {
			bench = append(bench, benchChamp{ID: ids[(i+off)%len(ids)]})
		}
		p := makePoolReport(id, bench, &d)
		if p == nil || len(p.ids) != 11 || strings.Count(p.text, "%") != len(p.ids) {
			t.Fatal(id, p)
		}
		for _, line := range strings.Split(p.text, "\n") {
			w, _ := textSize(line, 16, false)
			maxPool = max(maxPool, w)
			if w > ref || !shareFits(line) {
				t.Error(line, w)
			}
		}
	}
	t.Log("max pool width", maxPool)
	widest := 0
	distribution := [2]map[int]int{{}, {}}
	for _, c := range d.Champions {
		for mode := 0; mode < 2; mode++ {
			plain := mode == 1
			lines := shareLinesMode(c, &d, plain)
			distribution[mode][len(lines)]++
			title := c.Title
			if len(lines) > 0 && !strings.HasPrefix(lines[0], title+"-") {
				title, _, _ = strings.Cut(title, " · ")
			}
			if len(lines) < 3 || !strings.HasPrefix(lines[0], title+"-") {
				t.Errorf("missing heading or colors: %s %q", c.Title, lines)
				continue
			}
			var actual [3]string
			current := -1
			for j, line := range lines {
				w, _ := textSize(line, 16, false)
				widest = max(widest, w)
				if w > ref || !shareFits(line) {
					t.Errorf("%s width %d", line, w)
				}
				if j == 0 {
					line = strings.TrimPrefix(line, title+"-")
				}
				i := slices.IndexFunc(shareColors, func(color struct{ rarity, label string }) bool { return strings.HasPrefix(line, color.label+"-") })
				if i < 0 || i < current {
					t.Errorf("bad label: %q", line)
					continue
				}
				current = i
				if actual[i] != "" {
					actual[i] += "-"
				}
				actual[i] += strings.TrimPrefix(line, shareColors[i].label+"-")
			}
			for i, col := range shareColors {
				var want []string
				used := map[string]bool{}
				for rank := 0; rank < 3; rank++ {
					var name string
					var best float64
					for id, e := range c.AEst {
						a := d.Augments[id]
						if a == nil || a.Rarity != col.rarity || used[a.Name] || e[0] <= 0 || e[0] > 1 {
							continue
						}
						_, wr, _ := augEstimate(c, &d, id)
						if wr > best || wr == best && a.Name < name {
							name, best = a.Name, wr
						}
					}
					if name == "" {
						break
					}
					used[name] = true
					if !plain {
						name += fmt.Sprintf("%.0f%%", best*100)
					}
					want = append(want, name)
				}
				if len(want) != 3 || actual[i] != strings.Join(want, "-") {
					t.Errorf("%s %s: %q want %q", c.Title, col.label, actual[i], want)
				}
			}
			if c.Title == "亚索" || c.Title == "兰博" {
				t.Log(c.Title, lines)
			}
		}
	}
	t.Log(len(d.Champions), "max width", widest, "sample", ref, "line counts", distribution)
}

func TestFullNamesWithPunctuation(t *testing.T) {
	top := []sharePick{{"鼓声暴起 低音轰鸣", .65}, {"小蜜蜂！！！", .58}, {"男爵之手", .57}}
	for _, plain := range []bool{true, false} {
		got := strings.Join(formatShareColor("亚索", "黄金", top, plain), "\n")
		for _, p := range top {
			if !strings.Contains(got, p.name) {
				t.Fatal(got)
			}
		}
	}
}
func TestShareReview(t *testing.T) {
	var r shareReview
	for _, id := range []int{1, 2, 3, 4, 5, 6, 5} {
		r.record(77, id, []string{"推荐", "测试"})
	}
	if len(r.rows) != 5 || r.rows[0].id != 2 || r.rows[4].id != 5 || r.rows[4].text != "推荐\n测试" {
		t.Fatal(r.rows)
	}
	r.record(78, 3, []string{"新局"})
	if len(r.rows) != 1 || r.rows[0].text != "新局" {
		t.Fatal(r.rows)
	}
}
func TestShareRank(t *testing.T) {
	c := &dbChamp{Title: "测试", ABase: .5, AEst: map[string][2]float64{"a": {.51}, "b": {.6}, "c": {.7}, "d": {.554}, "z": {.99}, "x": {.7}}}
	db := &recoDB{Augments: map[string]*dbAug{"a": {Name: "甲", Rarity: "gold"}, "b": {Name: "乙", Rarity: "gold"}, "c": {Name: "丙", Rarity: "gold"}, "d": {Name: "丁", Rarity: "gold"}, "z": {Name: "银卡", Rarity: "silver"}, "x": {Name: "丙", Rarity: "gold"}}}
	lines := shareAugLines(c, db)
	if strings.Join(lines, ";") != "测试-黄金-丙70%-乙60%-丁55%;白银-银卡99%" {
		t.Fatal(lines)
	}
	for _, stop := range []int{3, 6} {
		calls := 0
		ok := shareBatch(lines, func() bool { return calls < stop }, func(s string) bool { calls++; return true }, func(time.Duration) {})
		if ok != (stop == 6) || calls != stop {
			t.Fatal(stop, ok, calls)
		}
	}
}
func TestShareRoom(t *testing.T) {
	db := &recoDB{byID: map[int]*dbChamp{42: {Title: "梅尔", Tier: 3, CNWR: .493}, 45: {Title: "凯尔", Tier: 1, CNWR: .561}, 46: {Title: "蔚", Tier: 4, CNWR: .473}}}
	pool := makePoolReport(42, []benchChamp{{ID: 45}, {ID: 46}, {ID: 45}, {ID: 42}}, db)
	want := "全池:凯尔T1 56.1%|梅尔T3 49.3%\n蔚T4 47.3%"
	if pool.text != want {
		t.Fatal(pool.text)
	}
	for _, change := range []string{"", "self", "bench"} {
		swap := change != ""
		reads, posts := 0, 0
		cli := whaleClient{get: func(path string) ([]byte, error) {
			switch path {
			case whaleSessionPath:
				reads++
				s := `{"localPlayerCellId":3,"queueId":2400,"gameId":123,"myTeam":[{},{},{"cellId":3,"championId":42},{},{}]}`
				if reads == 1 {
					s = strings.Replace(s, "{", `{"benchChampions":[{"championId":45},{"championId":46}],`, 1)
				} else {
					s = strings.Replace(s, "{", `{"benchChampionIds":[46,45],`, 1)
					if change == "self" {
						s = strings.Replace(s, "42", "43", 1)
					}
					if change == "bench" {
						s = strings.Replace(s, "45", "44", 1)
					}
				}
				return []byte(s), nil
			case whaleChats:
				return []byte(`[{"id":"room@chat","type":"championSelect"}]`), nil
			default:
				return []byte(`"ChampSelect"`), nil
			}
		}, post: func(path string, b []byte) error {
			posts++
			var m struct{ Body string }
			if path != whaleChats+"/room@chat/messages" || json.Unmarshal(b, &m) != nil || m.Body != want {
				t.Fatal(path, string(b))
			}
			return nil
		}}
		err := sharePoolToRoom(cli, 2400, pool)
		if swap && (err == nil || posts != 0) || !swap && (err != nil || posts != 1) {
			t.Fatal(swap, err, posts)
		}
	}
}
func TestShareInput(t *testing.T) {
	if unsafe.Sizeof(shareInput{}) != 40 {
		t.Fatal("unexpected INPUT size")
	}
	for _, stop := range []int{0, 1, 2, 3} {
		got := []string{}
		ok := shareChat("梅尔:甲>乙>丙", func() bool { return len(got) < stop }, func(s string) bool { got = append(got, s); return true }, func(time.Duration) {})
		if len(got) != stop || ok != (stop == 3) || ok && strings.Join(got, "|") != "|梅尔:甲>乙>丙|" {
			t.Fatal(stop, got)
		}
	}
	if shareFits("/all hello") || shareFits("a\nb") || shareFits(strings.Repeat("鲸", 19)) {
		t.Fatal("unsafe line")
	}
}
