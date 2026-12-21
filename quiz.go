package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type quizMeld struct {
	Type  string `json:"type"`
	Tiles string `json:"tiles"`
	Open  bool   `json:"open"`
}

type quizQuestion struct {
	Mode           string     `json:"mode"`
	Hand           string     `json:"hand"`
	WinTile        string     `json:"winTile"`
	Melds          []quizMeld `json:"melds"`
	Discards       []string   `json:"discards"`
	Dealer         bool       `json:"dealer"`
	Tsumo          bool       `json:"tsumo"`
	RoundWind      int        `json:"roundWind"`
	SeatWind       int        `json:"seatWind"`
	DoraIndicators []string   `json:"doraIndicators"`
	UraIndicators  []string   `json:"uraIndicators"`
	Riichi         bool       `json:"riichi"`
	DoubleRiichi   bool       `json:"doubleRiichi"`
	Ippatsu        bool       `json:"ippatsu"`
	Haitei         bool       `json:"haitei"`
	Houtei         bool       `json:"houtei"`
	Rinshan        bool       `json:"rinshan"`
	Chankan        bool       `json:"chankan"`
	MaxKan         int        `json:"-"`
	Answer         any        `json:"answer"`
}

type quizGroup struct {
	tiles   []int
	triplet bool
}

var quizSeedOnce sync.Once
var quizHTTPClient = &http.Client{Timeout: 2 * time.Second}

func quizRandom() *rand.Rand {
	quizSeedOnce.Do(func() { rand.Seed(time.Now().UnixNano()) })
	return rand.New(rand.NewSource(rand.Int63()))
}

func quizError(w http.ResponseWriter, status int, message string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func handleQuiz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		quizError(w, http.StatusMethodNotAllowed, "GETのみ対応しています")
		return
	}
	mode := r.URL.Query().Get("mode")
	if mode == "" {
		mode = "total"
	}
	if mode != "fu" && mode != "score" && mode != "total" {
		quizError(w, http.StatusBadRequest, "modeはfu、score、totalのいずれかです")
		return
	}
	maxKan := 1
	if s := r.URL.Query().Get("maxKan"); s != "" {
		var err error
		maxKan, err = strconv.Atoi(s)
		if err != nil || maxKan < 0 || maxKan > 4 {
			quizError(w, http.StatusBadRequest, "maxKanは0から4の整数です")
			return
		}
	}
	// 符の上限（点数計算・総合の出題のみ。0は上限なし）
	maxFu := 0
	if s := r.URL.Query().Get("maxFu"); s != "" {
		var err error
		maxFu, err = strconv.Atoi(s)
		if err != nil || (maxFu != 0 && (maxFu < 30 || maxFu > 110 || maxFu%10 != 0)) {
			quizError(w, http.StatusBadRequest, "maxFuは0（上限なし）または30から110まで10刻みの整数です")
			return
		}
	}
	rng := quizRandom()
	if mode == "score" {
		maxHonba := 0
		if s := r.URL.Query().Get("maxHonba"); s != "" {
			var err error
			maxHonba, err = strconv.Atoi(s)
			if err != nil || maxHonba < 0 || maxHonba > 20 {
				quizError(w, http.StatusBadRequest, "maxHonbaは0から20の整数です")
				return
			}
		}
		honba := rng.Intn(maxHonba + 1)
		dealer, tsumo := rng.Intn(2) == 0, rng.Intn(2) == 0
		han := rng.Intn(13) + 1
		fuChoices := []int{30, 40, 50, 60}
		if han >= 2 {
			fuChoices = append(fuChoices, 70, 80, 90, 100)
			if !tsumo || han >= 3 {
				fuChoices = append(fuChoices, 25)
			}
			if tsumo {
				fuChoices = append(fuChoices, 20)
			}
			if !tsumo || han >= 4 {
				fuChoices = append(fuChoices, 110)
			}
		}
		if maxFu > 0 {
			filtered := fuChoices[:0]
			for _, c := range fuChoices {
				if c <= maxFu {
					filtered = append(filtered, c)
				}
			}
			fuChoices = filtered
		}
		fu := fuChoices[rng.Intn(len(fuChoices))]
		dealerScore := addHonba(calcScore(true, tsumo, han, fu), tsumo, honba)
		childScore := addHonba(calcScore(false, tsumo, han, fu), tsumo, honba)
		score := childScore
		if dealer {
			score = dealerScore
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"mode": mode, "dealer": dealer, "tsumo": tsumo, "han": han,
			"fu": fu, "honba": honba, "answer": struct {
				ScoreResult
				DealerTotal int `json:"dealerTotal"`
				ChildTotal  int `json:"childTotal"`
			}{score, dealerScore.Total, childScore.Total},
		})
		return
	}
	var lastErr error
	attempts := 50
	if mode == "total" && maxFu > 0 {
		// 符の上限で破棄される分、試行回数を増やす
		attempts = 300
	}
	for attempt := 0; attempt < attempts; attempt++ {
		if r.Context().Err() != nil {
			return
		}
		q, ok := quizGenerate(rng, mode, maxKan)
		if !ok {
			continue
		}
		answer, err := quizEvaluate(r, q)
		if err != nil {
			lastErr = err
			continue
		}
		if mode == "total" && maxFu > 0 {
			var fu int
			if json.Unmarshal(answer["fu"], &fu) != nil || fu > maxFu {
				continue
			}
		}
		q.Answer = answer
		_ = json.NewEncoder(w).Encode(q)
		return
	}
	message := "問題を生成できませんでした"
	if lastErr != nil {
		message += ": " + lastErr.Error()
	}
	quizError(w, http.StatusServiceUnavailable, message)
}

// 牌は萬子・筒子・索子・字牌の順に0から33で表す。
func quizTile(tile int) string {
	if tile >= 27 {
		return fmt.Sprintf("%dz", tile-26)
	}
	return fmt.Sprintf("%d%c", tile%9+1, "mps"[tile/9])
}

func quizCompact(tiles []int) string {
	tiles = append([]int(nil), tiles...)
	sort.Ints(tiles)
	var b strings.Builder
	for suit := 0; suit < 4; suit++ {
		start := b.Len()
		for _, tile := range tiles {
			if tile/9 == suit {
				b.WriteByte(byte('1' + tile%9))
			}
		}
		if b.Len() > start {
			b.WriteByte("mpsz"[suit])
		}
	}
	return b.String()
}

func quizSequence(suit, start int) quizGroup {
	t := suit*9 + start
	return quizGroup{tiles: []int{t, t + 1, t + 2}}
}

func quizTriplet(tile int) quizGroup {
	return quizGroup{tiles: []int{tile, tile, tile}, triplet: true}
}

func quizGenerate(rng *rand.Rand, mode string, maxKan int) (quizQuestion, bool) {
	q := quizQuestion{
		Mode: mode, Melds: []quizMeld{}, Discards: []string{},
		DoraIndicators: []string{}, UraIndicators: []string{}, MaxKan: maxKan,
		RoundWind: rng.Intn(4), SeatWind: rng.Intn(4), Tsumo: rng.Intn(2) == 0,
	}
	q.Dealer = q.SeatWind == 0
	var groups []quizGroup
	var pair int
	sevenPairs := false
	kind := rng.Intn(10)
	suit := rng.Intn(3)
	switch kind {
	case 0, 1: // 断么九または平和
		for i := 0; i < 4; i++ {
			start := rng.Intn(7)
			if kind == 0 {
				start = 1 + rng.Intn(5)
			}
			groups = append(groups, quizSequence(rng.Intn(3), start))
		}
		pair = rng.Intn(3)*9 + 1 + rng.Intn(7)
	case 2: // 役牌
		groups = append(groups, quizTriplet(31+rng.Intn(3)))
		for i := 0; i < 3; i++ {
			groups = append(groups, quizSequence(rng.Intn(3), rng.Intn(7)))
		}
		pair = rng.Intn(34)
	case 3: // 七対子
		sevenPairs = true
		perm := rng.Perm(34)
		for _, t := range perm[:7] {
			groups = append(groups, quizGroup{tiles: []int{t, t}})
		}
	case 4, 5: // 混一色・清一色
		for i := 0; i < 4; i++ {
			if kind == 4 && rng.Intn(3) == 0 {
				groups = append(groups, quizTriplet(27+rng.Intn(7)))
			} else if rng.Intn(3) == 0 {
				groups = append(groups, quizTriplet(suit*9+rng.Intn(9)))
			} else {
				groups = append(groups, quizSequence(suit, rng.Intn(7)))
			}
		}
		pair = suit*9 + rng.Intn(9)
		if kind == 4 && rng.Intn(2) == 0 {
			pair = 27 + rng.Intn(7)
		}
	case 6: // 対々和
		perm := rng.Perm(34)
		for _, t := range perm[:4] {
			groups = append(groups, quizTriplet(t))
		}
		pair = perm[4]
	case 7: // 三色同順
		start := rng.Intn(7)
		for s := 0; s < 3; s++ {
			groups = append(groups, quizSequence(s, start))
		}
		groups = append(groups, quizSequence(rng.Intn(3), rng.Intn(7)))
		pair = rng.Intn(34)
	case 8: // 一気通貫
		for start := 0; start < 9; start += 3 {
			groups = append(groups, quizSequence(suit, start))
		}
		groups = append(groups, quizSequence(rng.Intn(3), rng.Intn(7)))
		pair = rng.Intn(34)
	default: // 門前の一般形
		for i := 0; i < 4; i++ {
			if rng.Intn(4) == 0 {
				groups = append(groups, quizTriplet(rng.Intn(34)))
			} else {
				groups = append(groups, quizSequence(rng.Intn(3), rng.Intn(7)))
			}
		}
		pair = rng.Intn(34)
	}
	var counts [34]int
	if !sevenPairs {
		counts[pair] = 2
	}
	for _, g := range groups {
		for _, t := range g.tiles {
			counts[t]++
			if counts[t] > 4 {
				return q, false
			}
		}
	}
	var concealed []int
	if !sevenPairs {
		concealed = append(concealed, pair, pair)
	}
	open, kans := false, 0
	// 少なくとも一面子を手牌に残して、そこから上がり牌を選ぶ。
	keep := rng.Intn(len(groups))
	var winCandidates []int
	for i, g := range groups {
		melded := false
		if !sevenPairs && i != keep {
			if g.triplet && kans < maxKan && counts[g.tiles[0]] < 4 && rng.Intn(5) == 0 {
				t := g.tiles[0]
				counts[t]++
				kans++
				isOpen := rng.Intn(2) == 0
				typ := "ankan"
				if isOpen {
					typ, open = "kan", true
				}
				q.Melds = append(q.Melds, quizMeld{Type: typ, Tiles: quizCompact([]int{t, t, t, t}), Open: isOpen})
				melded = true
			} else if kind != 9 && rng.Intn(4) == 0 {
				typ := "chi"
				if g.triplet {
					typ = "pon"
				}
				q.Melds = append(q.Melds, quizMeld{Type: typ, Tiles: quizCompact(g.tiles), Open: true})
				open, melded = true, true
			}
		}
		if !melded {
			for _, t := range g.tiles {
				winCandidates = append(winCandidates, len(concealed))
				concealed = append(concealed, t)
			}
		}
	}
	winIndex := winCandidates[rng.Intn(len(winCandidates))]
	win := concealed[winIndex]
	concealed = append(concealed[:winIndex], concealed[winIndex+1:]...)
	q.Hand, q.WinTile = quizCompact(concealed), quizTile(win)
	if !open && rng.Intn(2) == 0 {
		if kans == 0 && rng.Intn(12) == 0 {
			q.DoubleRiichi = true
		} else {
			q.Riichi = true
		}
		q.Ippatsu = rng.Intn(5) == 0
	}
	if q.Tsumo {
		if kans > 0 && !q.Ippatsu && rng.Intn(8) == 0 {
			q.Rinshan = true
		} else if rng.Intn(10) == 0 {
			q.Haitei = true
		}
	} else if rng.Intn(10) == 0 {
		q.Houtei = true
	} else if !q.Ippatsu && rng.Intn(10) == 0 {
		q.Chankan = true
	}
	// 表示牌・捨て牌も含め、実在する牌の枚数を守る。
	doraCount := 1 + kans
	for i := 0; i < doraCount; i++ {
		t, ok := quizUnusedTile(rng, &counts, nil)
		if !ok {
			return q, false
		}
		q.DoraIndicators = append(q.DoraIndicators, quizTile(t))
	}
	if (q.Riichi || q.DoubleRiichi) && rng.Intn(2) == 0 {
		for i := 0; i < doraCount; i++ {
			t, ok := quizUnusedTile(rng, &counts, nil)
			if !ok {
				return q, false
			}
			q.UraIndicators = append(q.UraIndicators, quizTile(t))
		}
	}
	var handCounts [34]int
	for _, t := range concealed {
		handCounts[t]++
	}
	var meldCounts [34]int
	for t := range counts {
		// 和了牌と表示牌は副露には含めない。
		meldCounts[t] = counts[t] - handCounts[t]
	}
	meldCounts[win]--
	for _, indicator := range append(append([]string{}, q.DoraIndicators...), q.UraIndicators...) {
		meldCounts[quizParseTile(indicator)]--
	}
	var waits [34]bool
	for t := 0; t < 34; t++ {
		if handCounts[t]+meldCounts[t] >= 4 {
			continue
		}
		handCounts[t]++
		waits[t] = quizWinningShape(handCounts, len(q.Melds))
		handCounts[t]--
	}
	for i, n := 0, 6+rng.Intn(7); i < n; i++ {
		t, ok := quizUnusedTile(rng, &counts, &waits)
		if !ok {
			return q, false
		}
		q.Discards = append(q.Discards, quizTile(t))
	}
	return q, true
}

func quizParseTile(s string) int {
	return strings.IndexByte("mpsz", s[1])*9 + int(s[0]-'1')
}

func quizUnusedTile(rng *rand.Rand, counts *[34]int, excluded *[34]bool) (int, bool) {
	var choices []int
	for t, n := range counts {
		if n < 4 && (excluded == nil || !excluded[t]) {
			choices = append(choices, t)
		}
	}
	if len(choices) == 0 {
		return 0, false
	}
	t := choices[rng.Intn(len(choices))]
	counts[t]++
	return t, true
}

// 副露を除く牌で通常形・七対子・国士無双を判定する。
func quizWinningShape(counts [34]int, melds int) bool {
	if melds == 0 {
		pairs := 0
		for _, n := range counts {
			if n == 2 {
				pairs++
			}
		}
		if pairs == 7 {
			return true
		}
		orphans := [13]int{0, 8, 9, 17, 18, 26, 27, 28, 29, 30, 31, 32, 33}
		total, hasPair := 0, false
		for _, t := range orphans {
			if counts[t] == 0 {
				break
			}
			total += counts[t]
			hasPair = hasPair || counts[t] >= 2
		}
		if total == 14 && hasPair {
			return true
		}
	}
	for t, n := range counts {
		if n >= 2 {
			counts[t] -= 2
			if quizRemoveGroups(&counts, 4-melds) {
				return true
			}
			counts[t] += 2
		}
	}
	return false
}

func quizRemoveGroups(counts *[34]int, remaining int) bool {
	first := -1
	for t, n := range counts {
		if n > 0 {
			first = t
			break
		}
	}
	if first < 0 {
		return remaining == 0
	}
	if remaining <= 0 {
		return false
	}
	if counts[first] >= 3 {
		counts[first] -= 3
		ok := quizRemoveGroups(counts, remaining-1)
		counts[first] += 3
		if ok {
			return true
		}
	}
	if first < 27 && first%9 <= 6 && counts[first+1] > 0 && counts[first+2] > 0 {
		counts[first]--
		counts[first+1]--
		counts[first+2]--
		ok := quizRemoveGroups(counts, remaining-1)
		counts[first]++
		counts[first+1]++
		counts[first+2]++
		return ok
	}
	return false
}

func quizEvaluate(r *http.Request, q quizQuestion) (map[string]json.RawMessage, error) {
	data, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}
	var input map[string]any
	if err := json.Unmarshal(data, &input); err != nil {
		return nil, err
	}
	delete(input, "mode")
	delete(input, "answer")
	delete(input, "discards")
	input["maxKan"] = q.MaxKan
	data, err = json.Marshal(input)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "http://127.0.0.1:8089/api/eval", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := quizHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var result map[string]json.RawMessage
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return nil, fmt.Errorf("evalの応答が不正です: %w", err)
	}
	if e, ok := result["error"]; ok && string(e) != "null" && string(e) != "\"\"" {
		var message string
		if json.Unmarshal(e, &message) != nil {
			message = string(e)
		}
		return nil, errors.New(message)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("evalのHTTPステータス: %d", resp.StatusCode)
	}
	// 評価APIの符内訳・点数の別表記も出題用の形式に揃える。
	if _, ok := result["fuDetails"]; !ok {
		for _, key := range []string{"fuBreakdown", "fu_breakdown"} {
			if v, exists := result[key]; exists {
				result["fuDetails"] = v
				break
			}
		}
	}
	var score map[string]json.RawMessage
	_ = json.Unmarshal(result["score"], &score)
	for _, key := range []string{"total", "label", "payments"} {
		if _, ok := result[key]; !ok && score != nil {
			result[key] = score[key]
		}
	}
	answer := make(map[string]json.RawMessage)
	for _, key := range []string{"yaku", "han", "fuRaw", "fu", "fuDetails", "total", "label", "payments"} {
		value, ok := result[key]
		if !ok || len(value) == 0 || string(value) == "null" {
			return nil, fmt.Errorf("evalの応答に%sがありません", key)
		}
		answer[key] = value
	}
	return answer, nil
}
