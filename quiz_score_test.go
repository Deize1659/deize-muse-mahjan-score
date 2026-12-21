package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestQuizIndicatorsAndDiscards(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	seenKan, seenUra := false, false
	for i := 0; i < 5000; i++ {
		q, ok := quizGenerate(rng, "total", 4)
		if !ok {
			continue
		}
		var counts, hand [34]int
		add := func(s string, target *[34]int) {
			tiles, _, err := parseEvalTiles(s)
			if err != nil {
				t.Fatal(err)
			}
			for _, tile := range tiles {
				target[tile]++
			}
		}
		add(q.Hand, &hand)
		counts = hand
		add(q.WinTile, &counts)
		kans := 0
		for _, m := range q.Melds {
			add(m.Tiles, &counts)
			if m.Type == "kan" || m.Type == "ankan" {
				kans++
			}
		}
		seenKan = seenKan || kans > 0
		if len(q.DoraIndicators) != 1+kans || (len(q.UraIndicators) != 0 && len(q.UraIndicators) != 1+kans) {
			t.Fatalf("kans=%d dora=%v ura=%v", kans, q.DoraIndicators, q.UraIndicators)
		}
		seenUra = seenUra || len(q.UraIndicators) > 0
		for _, tile := range append(append([]string{}, q.DoraIndicators...), q.UraIndicators...) {
			add(tile, &counts)
		}
		for _, tile := range q.Discards {
			tileIndex := quizParseTile(tile)
			hand[tileIndex]++
			if quizWinningShape(hand, len(q.Melds)) {
				t.Fatalf("discard %s is a winning tile: %+v", tile, q)
			}
			hand[tileIndex]--
			add(tile, &counts)
		}
		for tile, count := range counts {
			if count > 4 {
				t.Fatalf("tile %s appears %d times", quizTile(tile), count)
			}
		}
	}
	if !seenKan || !seenUra {
		t.Fatalf("missing generated cases: kan=%v ura=%v", seenKan, seenUra)
	}
}

func TestScoreHonba(t *testing.T) {
	for _, tc := range []struct {
		dealer, tsumo bool
		want          ScoreResult
	}{
		{true, false, ScoreResult{2100, "", map[string]int{"ron": 2100}}},
		{false, false, ScoreResult{1600, "", map[string]int{"ron": 1600}}},
		{true, true, ScoreResult{2100, "", map[string]int{"all": 700}}},
		{false, true, ScoreResult{1700, "", map[string]int{"dealerPay": 700, "nonDealerPay": 500}}},
	} {
		body := fmt.Sprintf(`{"dealer":%t,"tsumo":%t,"han":1,"fu":30,"honba":2}`, tc.dealer, tc.tsumo)
		w := httptest.NewRecorder()
		handleScore(w, httptest.NewRequest(http.MethodPost, "/api/score", strings.NewReader(body)))
		var got ScoreResult
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("dealer=%t tsumo=%t: got %+v, want %+v (err %v)", tc.dealer, tc.tsumo, got, tc.want, err)
		}
	}
	w := httptest.NewRecorder()
	handleScore(w, httptest.NewRequest(http.MethodPost, "/api/score", strings.NewReader(`{"honba":-1}`)))
	if !strings.Contains(w.Body.String(), `"error"`) {
		t.Fatalf("negative honba accepted: %s", w.Body.String())
	}
}

func TestScoreQuizHonba(t *testing.T) {
	for _, query := range []string{"", "&maxHonba=20"} {
		for i := 0; i < 100; i++ {
			w := httptest.NewRecorder()
			handleQuiz(w, httptest.NewRequest(http.MethodGet, "/api/quiz?mode=score"+query, nil))
			var q struct {
				Dealer bool `json:"dealer"`
				Tsumo  bool `json:"tsumo"`
				Han    int  `json:"han"`
				Fu     int  `json:"fu"`
				Honba  int  `json:"honba"`
				Answer struct {
					ScoreResult
					DealerTotal int `json:"dealerTotal"`
					ChildTotal  int `json:"childTotal"`
				} `json:"answer"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &q); err != nil || w.Code != http.StatusOK {
				t.Fatalf("bad response: %s, %v", w.Body.String(), err)
			}
			if q.Honba < 0 || q.Honba > 20 || (query == "" && q.Honba != 0) {
				t.Fatalf("invalid honba: %+v", q)
			}
			dealer := addHonba(calcScore(true, q.Tsumo, q.Han, q.Fu), q.Tsumo, q.Honba)
			child := addHonba(calcScore(false, q.Tsumo, q.Han, q.Fu), q.Tsumo, q.Honba)
			want := child
			if q.Dealer {
				want = dealer
			}
			if q.Answer.DealerTotal != dealer.Total || q.Answer.ChildTotal != child.Total || !reflect.DeepEqual(q.Answer.ScoreResult, want) {
				t.Fatalf("inconsistent response: %s", w.Body.String())
			}
		}
	}
	for _, value := range []string{"-1", "21", "abc", "1.5"} {
		w := httptest.NewRecorder()
		handleQuiz(w, httptest.NewRequest(http.MethodGet, "/api/quiz?mode=score&maxHonba="+value, nil))
		if w.Code != http.StatusBadRequest {
			t.Errorf("maxHonba=%s: status %d", value, w.Code)
		}
	}
}

func TestScoreQuizMaxFu(t *testing.T) {
	for _, maxFu := range []int{30, 50, 110} {
		for i := 0; i < 100; i++ {
			w := httptest.NewRecorder()
			handleQuiz(w, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/quiz?mode=score&maxFu=%d", maxFu), nil))
			if w.Code != http.StatusOK {
				t.Fatalf("maxFu=%d: status %d body %s", maxFu, w.Code, w.Body.String())
			}
			var q struct {
				Fu int `json:"fu"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &q); err != nil {
				t.Fatal(err)
			}
			if q.Fu > maxFu {
				t.Fatalf("maxFu=%d: fu=%d", maxFu, q.Fu)
			}
		}
	}
	for _, value := range []string{"-30", "20", "35", "120", "abc"} {
		w := httptest.NewRecorder()
		handleQuiz(w, httptest.NewRequest(http.MethodGet, "/api/quiz?mode=score&maxFu="+value, nil))
		if w.Code != http.StatusBadRequest {
			t.Errorf("maxFu=%s: status %d", value, w.Code)
		}
	}
}
