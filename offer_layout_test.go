package main

import (
	"image"
	"image/draw"
	"image/jpeg"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWhaleFourSlotEV(t *testing.T) {
	vals := []float64{.45, .46, .48, .49}
	pool := []float64{.43, .46, .48, .52, .54, .58}
	bonus := []float64{0, .015, 0, .01}
	for _, up := range [][]float64{nil, {.45, .47, .50, .56, .61}} {
		for mask := 0; mask < 16; mask++ {
			can := make([]bool, 4)
			for i := range can {
				can[i] = mask&(1<<i) != 0
			}
			got := rerollEVSlots(vals, can, pool, up, bonus)
			for i := range can {
				want := 0.
				if can[i] {
					want = evReroll(vals, can, i, pool, up, bonus) - maxf(vals)
				}
				if math.Abs(want-got[i]) > 1e-12 {
					t.Fatalf("mask %d slot %d: got %v want %v", mask, i, got[i], want)
				}
			}
		}
	}
}

func TestWhaleCardGeometry(t *testing.T) {
	for _, n := range []int{3, 4} {
		for _, h := range []float64{720, 1080, 1440, 2160} {
			w := h * 16 / 9
			for i := 0; i < n; i++ {
				if got := slotOfX(w/2+offerOffset(i, n)*h, w, h, n); got != i {
					t.Fatalf("%d cards slot %d => %d", n, i, got)
				}
			}
		}
	}
}

func TestWhaleOfferReplay(t *testing.T) {
	if os.Getenv("WHALE_FOUR_JPG") == "" {
		t.Skip("optional local screenshots")
	}
	setDB(recoLoadDB())
	loadAugTemplates()
	augState.slots = [maxOfferCards]slotTrack{}
	defer func() { augState.slots = [maxOfferCards]slotTrack{} }()
	for _, tc := range []struct {
		src   string
		hero  int
		names string
	}{
		{"WHALE_FOUR_JPG", 163, "炽烈黎明/穿针引线/魔法飞弹/循环往复"},
		{"WHALE_THREE_JPG", 904, "海洋龙魂/终极循环往复/史莱姆时间"},
	} {
		fh, e := os.Open(os.Getenv(tc.src))
		if e != nil {
			t.Fatal(e)
		}
		raw, e := jpeg.Decode(fh)
		fh.Close()
		if e != nil {
			t.Fatal(e)
		}
		im := image.NewRGBA(raw.Bounds())
		draw.Draw(im, im.Bounds(), raw, image.Point{}, draw.Src)
		reco.Lock()
		reco.myChamp = tc.hero
		reco.gameMode = "KIWI"
		reco.Unlock()
		names := strings.Split(tc.names, "/")
		n, frames := offerLayout(im)
		if n != len(names) || frames < 2 {
			t.Fatalf("auto gate layout=%d frames=%d", n, frames)
		}
		scan, fresh := scanOfferLayout(im, true, false, n)
		if !scan.ok || len(scan.choices) != n {
			t.Fatalf("fast scan %d/%d, reason %s", len(scan.choices), n, scan.reason)
		}
		cs := trackOffer(scan.choices, fresh, im.Bounds().Dy(), time.Now())
		if len(cs) != n {
			t.Fatalf("unexpected cache %d", len(cs))
		}
		start := time.Now()
		ct := buildAugContent(cs, 0, tc.hero)
		latest := slotLatestIDs()
		winners := 0
		for i, c := range cs {
			if c.Slot != i || !fresh[i] || c.Name != names[i] || c.Est <= 0 || latest[i] != c.ID || !strings.Contains(ct.cards[i].label, "%") {
				t.Errorf("slot %d: %s / %s", i, c.Name, ct.cards[i].label)
			}
			if ct.cards[i].best {
				winners++
			}
			t.Logf("%d: %s %s", i, c.Name, ct.cards[i].label)
		}
		if winners != 1 {
			t.Fatalf("best count %d", winners)
		}
		t.Log("label computation", time.Since(start))
		if n == 4 {
			next := cs[3]
			next.ID = cs[3].ID + "-new"
			trackOffer([]augChoice{next}, fresh, 1440, time.Now())
			if slotLatestIDs()[3] != next.ID {
				t.Fatal("fourth slot instant click")
			}
			if again := trackOffer([]augChoice{next}, fresh, 1440, time.Now()); len(again) != 4 || again[3].ID != next.ID {
				t.Fatal("fourth slot change")
			}
		}
	}
}
