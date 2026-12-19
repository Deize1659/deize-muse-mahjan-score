package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
)

type evalMeld struct {
	Type  string `json:"type"`
	Tiles string `json:"tiles"`
	Open  bool   `json:"open"`
}

type evalInput struct {
	Hand           string     `json:"hand"`
	WinTile        string     `json:"winTile"`
	Tsumo          bool       `json:"tsumo"`
	Dealer         bool       `json:"dealer"`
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
	Melds          []evalMeld `json:"melds"`
	MaxKan         *int       `json:"maxKan"`
}

type evalYaku struct {
	Name string `json:"name"`
	Han  int    `json:"han"`
}

type evalResult struct {
	Yaku      []evalYaku     `json:"yaku"`
	Han       int            `json:"han"`
	FuRaw     int            `json:"fuRaw"`
	Fu        int            `json:"fu"`
	FuDetails []string       `json:"fuDetails"`
	Total     int            `json:"total"`
	Label     string         `json:"label"`
	Payments  map[string]int `json:"payments"`
	Menzen    bool           `json:"menzen"`
}

// 牌は萬子、筒子、索子、字牌の順に0〜33で表す。
type evalGroup struct {
	tile  int
	seq   bool
	kan   bool
	open  bool
	fixed bool
}

type evalContext struct {
	in     evalInput
	counts [34]int
	win    int
	red    int
	menzen bool
	groups []evalGroup
	dora   []int
	ura    []int
}

func parseEvalTiles(s string) ([]int, int, error) {
	var tiles []int
	var digits []byte
	red := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			digits = append(digits, c)
			continue
		}
		suit := -1
		switch c {
		case 'm':
			suit = 0
		case 'p':
			suit = 1
		case 's':
			suit = 2
		case 'z':
			suit = 3
		}
		if suit < 0 || len(digits) == 0 {
			return nil, 0, fmt.Errorf("牌の表記が不正です")
		}
		for _, d := range digits {
			n := int(d - '0')
			if n == 0 {
				if suit == 3 {
					return nil, 0, fmt.Errorf("牌の表記が不正です")
				}
				n = 5
				red++
			}
			if n < 1 || (suit == 3 && n > 7) {
				return nil, 0, fmt.Errorf("牌の表記が不正です")
			}
			tiles = append(tiles, suit*9+n-1)
		}
		digits = digits[:0]
	}
	if len(digits) != 0 {
		return nil, 0, fmt.Errorf("牌の表記が不正です")
	}
	return tiles, red, nil
}

func nextDora(t int) int {
	if t < 27 {
		return t/9*9 + (t%9+1)%9
	}
	if t < 31 {
		return 27 + (t-27+1)%4
	}
	return 31 + (t-31+1)%3
}

func prepareEval(in evalInput) (*evalContext, error) {
	c := &evalContext{in: in, menzen: true}
	if in.RoundWind < 0 || in.RoundWind > 3 || in.SeatWind < 0 || in.SeatWind > 3 || len(in.Melds) > 4 {
		return nil, fmt.Errorf("入力が不正です")
	}
	maxKan := 4
	if in.MaxKan != nil {
		maxKan = *in.MaxKan
	}
	if maxKan < 0 || maxKan > 4 {
		return nil, fmt.Errorf("maxKanは0から4の整数です")
	}
	kanCount := 0
	for _, m := range in.Melds {
		if m.Type == "kan" || m.Type == "ankan" {
			kanCount++
		}
	}
	if kanCount > maxKan {
		return nil, fmt.Errorf("カンの個数が上限を超えています")
	}
	hand, red, err := parseEvalTiles(in.Hand)
	if err != nil || len(hand) != 13-3*len(in.Melds) {
		return nil, fmt.Errorf("手牌の枚数または表記が不正です")
	}
	win, winRed, err := parseEvalTiles(in.WinTile)
	if err != nil || len(win) != 1 {
		return nil, fmt.Errorf("和了牌が不正です")
	}
	c.win = win[0]
	c.red = red + winRed
	for _, t := range hand {
		c.counts[t]++
	}
	c.counts[c.win]++
	for _, m := range in.Melds {
		tiles, r, err := parseEvalTiles(m.Tiles)
		if err != nil {
			return nil, fmt.Errorf("副露の表記が不正です")
		}
		sort.Ints(tiles)
		g := evalGroup{fixed: true, open: m.Open && m.Type != "ankan"}
		switch m.Type {
		case "chi":
			if len(tiles) != 3 || tiles[0] >= 27 || tiles[0]/9 != tiles[2]/9 || tiles[1] != tiles[0]+1 || tiles[2] != tiles[0]+2 {
				return nil, fmt.Errorf("副露の順子が不正です")
			}
			g.seq = true
		case "pon", "kan", "ankan":
			n := 3
			if m.Type != "pon" {
				n = 4
				g.kan = true
			}
			if len(tiles) != n {
				return nil, fmt.Errorf("副露の枚数が不正です")
			}
			for _, t := range tiles {
				if t != tiles[0] {
					return nil, fmt.Errorf("副露の牌が不正です")
				}
			}
		default:
			return nil, fmt.Errorf("副露の種類が不正です")
		}
		g.tile = tiles[0]
		if g.open {
			c.menzen = false
		}
		c.groups = append(c.groups, g)
		c.red += r
		for _, t := range tiles {
			c.counts[t]++
		}
	}
	for _, n := range c.counts {
		if n > 4 {
			return nil, fmt.Errorf("同じ牌は4枚までです")
		}
	}
	for _, x := range []struct {
		input []string
		out   *[]int
	}{{in.DoraIndicators, &c.dora}, {in.UraIndicators, &c.ura}} {
		for _, s := range x.input {
			t, _, err := parseEvalTiles(s)
			if err != nil || len(t) != 1 {
				return nil, fmt.Errorf("ドラ表示牌が不正です")
			}
			*x.out = append(*x.out, nextDora(t[0]))
		}
	}
	return c, nil
}

func terminal(t int) bool { return t >= 27 || t%9 == 0 || t%9 == 8 }
func simple(t int) bool   { return !terminal(t) }
func valuePair(t int, in evalInput) int {
	n := 0
	if t >= 31 {
		n++
	}
	if t == 27+in.RoundWind {
		n++
	}
	if t == 27+in.SeatWind {
		n++
	}
	return n
}

// 和了牌を使う面子も区別し、待ちとロン時の暗刻を評価する。
func (c *evalContext) evaluate() (*evalResult, error) {
	var best *evalResult
	shapes := false
	consider := func(r *evalResult) {
		if r != nil && (best == nil || r.Han > best.Han || (r.Han == best.Han && r.Fu > best.Fu)) {
			best = r
		}
	}
	if len(c.groups) == 0 {
		pairs, unique, hasPair := 0, 0, false
		orphans := []int{0, 8, 9, 17, 18, 26, 27, 28, 29, 30, 31, 32, 33}
		for _, n := range c.counts {
			if n == 2 {
				pairs++
			}
		}
		for _, t := range orphans {
			if c.counts[t] > 0 {
				unique++
			}
			if c.counts[t] >= 2 {
				hasPair = true
			}
		}
		if unique == 13 && hasPair {
			shapes = true
			consider(c.scoreShape(nil, -1, -2, "国士無双"))
		}
		if pairs == 7 {
			shapes = true
			consider(c.scoreShape(nil, -1, -2, "七対子"))
		}
	}
	counts := c.counts
	for _, g := range c.groups {
		n := 3
		if g.kan {
			n = 4
		}
		for i := 0; i < n; i++ {
			t := g.tile
			if g.seq {
				t += i
			}
			counts[t]--
		}
	}
	need := 4 - len(c.groups)
	for p := 0; p < 34; p++ {
		if counts[p] < 2 {
			continue
		}
		counts[p] -= 2
		var walk func([]evalGroup)
		walk = func(hidden []evalGroup) {
			first := -1
			for i, n := range counts {
				if n > 0 {
					first = i
					break
				}
			}
			if first < 0 {
				if len(hidden) != need {
					return
				}
				shapes = true
				groups := append(append([]evalGroup{}, c.groups...), hidden...)
				if p == c.win {
					consider(c.scoreShape(groups, p, -1, ""))
				}
				for i := len(c.groups); i < len(groups); i++ {
					g := groups[i]
					if (!g.seq && g.tile == c.win) || (g.seq && c.win >= g.tile && c.win <= g.tile+2) {
						consider(c.scoreShape(groups, p, i, ""))
					}
				}
				return
			}
			if len(hidden) >= need {
				return
			}
			if counts[first] >= 3 {
				counts[first] -= 3
				walk(append(hidden, evalGroup{tile: first}))
				counts[first] += 3
			}
			if first < 27 && first%9 <= 6 && counts[first+1] > 0 && counts[first+2] > 0 {
				counts[first]--
				counts[first+1]--
				counts[first+2]--
				walk(append(hidden, evalGroup{tile: first, seq: true}))
				counts[first]++
				counts[first+1]++
				counts[first+2]++
			}
		}
		walk(nil)
		counts[p] += 2
	}
	if best != nil {
		return best, nil
	}
	if shapes {
		return nil, fmt.Errorf("役がありません")
	}
	return nil, fmt.Errorf("和了形ではありません")
}

func (c *evalContext) scoreShape(groups []evalGroup, pair, winGroup int, special string) *evalResult {
	in := c.in
	var yakuman []evalYaku
	addYakuman := func(name string) { yakuman = append(yakuman, evalYaku{name, 13}) }
	if special == "国士無双" {
		addYakuman("国士無双")
	}
	allHonors, allTerminals, allGreen := true, true, true
	var suits [3]bool
	honors, allOutside, allSimple := false, true, true
	for t, n := range c.counts {
		if n == 0 {
			continue
		}
		if t < 27 {
			suits[t/9] = true
			allHonors = false
		} else {
			honors = true
		}
		if t >= 27 || (t%9 != 0 && t%9 != 8) {
			allTerminals = false
		}
		if t != 19 && t != 20 && t != 21 && t != 23 && t != 25 && t != 32 {
			allGreen = false
		}
		if !terminal(t) {
			allOutside = false
		}
		if !simple(t) {
			allSimple = false
		}
	}
	if allHonors {
		addYakuman("字一色")
	}
	if allTerminals {
		addYakuman("清老頭")
	}
	if allGreen {
		addYakuman("緑一色")
	}
	if len(c.groups) == 0 && special != "国士無双" {
		for s := 0; s < 3; s++ {
			if suits[s] && !suits[(s+1)%3] && !suits[(s+2)%3] && !honors {
				base := s * 9
				if c.counts[base] >= 3 && c.counts[base+8] >= 3 {
					ok := true
					for i := 1; i < 8; i++ {
						if c.counts[base+i] < 1 {
							ok = false
						}
					}
					if ok {
						addYakuman("九蓮宝燈")
					}
				}
			}
		}
	}
	seqs, trips, kans, concealed, dragonTrips, windTrips := 0, 0, 0, 0, 0, 0
	var seqCount, tripCount [34]int
	for i, g := range groups {
		if g.seq {
			seqs++
			seqCount[g.tile]++
			continue
		}
		trips++
		tripCount[g.tile]++
		if g.kan {
			kans++
		}
		if !g.open && (in.Tsumo || i != winGroup) {
			concealed++
		}
		if g.tile >= 31 {
			dragonTrips++
		}
		if g.tile >= 27 && g.tile <= 30 {
			windTrips++
		}
	}
	if special == "" {
		if concealed == 4 {
			addYakuman("四暗刻")
		}
		if kans == 4 {
			addYakuman("四槓子")
		}
		if dragonTrips == 3 {
			addYakuman("大三元")
		}
		if windTrips == 4 {
			addYakuman("大四喜")
		} else if windTrips == 3 && pair >= 27 && pair <= 30 {
			addYakuman("小四喜")
		}
	}
	if len(yakuman) > 0 {
		han := len(yakuman) * 13
		s := calcScore(in.Dealer, in.Tsumo, han, 30)
		return &evalResult{yakuman, han, 30, 30, []string{"役満: 表示用30符"}, s.Total, s.Label, s.Payments, c.menzen}
	}
	var yaku []evalYaku
	han := 0
	add := func(name string, h int) { yaku = append(yaku, evalYaku{name, h}); han += h }
	if c.menzen {
		if in.DoubleRiichi {
			add("ダブル立直", 2)
		} else if in.Riichi {
			add("立直", 1)
		}
		if in.Ippatsu && (in.Riichi || in.DoubleRiichi) {
			add("一発", 1)
		}
		if in.Tsumo {
			add("門前清自摸和", 1)
		}
	}
	if in.Haitei && in.Tsumo {
		add("海底摸月", 1)
	}
	if in.Houtei && !in.Tsumo {
		add("河底撈魚", 1)
	}
	if in.Rinshan && in.Tsumo {
		add("嶺上開花", 1)
	}
	if in.Chankan && !in.Tsumo {
		add("槍槓", 1)
	}
	if allSimple {
		add("断么九", 1)
	}
	waitFu := 0
	ryanmen := false
	if special == "" {
		if winGroup == -1 {
			waitFu = 2
		} else if groups[winGroup].seq {
			start := groups[winGroup].tile
			ryanmen = (c.win == start && start%9 != 6) || (c.win == start+2 && start%9 != 0)
			if !ryanmen {
				waitFu = 2
			}
		}
	}
	pinfu := special == "" && c.menzen && seqs == 4 && valuePair(pair, in) == 0 && ryanmen
	if pinfu {
		add("平和", 1)
	}
	if c.menzen && special == "" {
		n := 0
		for _, count := range seqCount {
			n += count / 2
		}
		if n >= 2 {
			add("二盃口", 3)
		} else if n == 1 {
			add("一盃口", 1)
		}
	}
	for _, g := range groups {
		if g.seq {
			continue
		}
		if g.tile == 27+in.RoundWind {
			add("場風", 1)
		}
		if g.tile == 27+in.SeatWind {
			add("自風", 1)
		}
		if g.tile >= 31 {
			add([]string{"白", "發", "中"}[g.tile-31], 1)
		}
	}
	if special == "" {
		for n := 0; n <= 6; n++ {
			if seqCount[n] > 0 && seqCount[9+n] > 0 && seqCount[18+n] > 0 {
				h := 2
				if !c.menzen {
					h--
				}
				add("三色同順", h)
				break
			}
		}
		for s := 0; s < 3; s++ {
			if seqCount[s*9] > 0 && seqCount[s*9+3] > 0 && seqCount[s*9+6] > 0 {
				h := 2
				if !c.menzen {
					h--
				}
				add("一気通貫", h)
				break
			}
		}
		outsideGroups := terminal(pair)
		for _, g := range groups {
			if g.seq {
				if g.tile%9 != 0 && g.tile%9 != 6 {
					outsideGroups = false
				}
			} else if !terminal(g.tile) {
				outsideGroups = false
			}
		}
		if outsideGroups && seqs > 0 {
			if honors {
				h := 2
				if !c.menzen {
					h--
				}
				add("混全帯么九", h)
			} else {
				h := 3
				if !c.menzen {
					h--
				}
				add("純全帯么九", h)
			}
		}
		if trips == 4 {
			add("対々和", 2)
		}
		if concealed >= 3 {
			add("三暗刻", 2)
		}
		if kans >= 3 {
			add("三槓子", 2)
		}
		for n := 0; n < 9; n++ {
			if tripCount[n] > 0 && tripCount[9+n] > 0 && tripCount[18+n] > 0 {
				add("三色同刻", 2)
				break
			}
		}
		if dragonTrips == 2 && pair >= 31 {
			add("小三元", 2)
		}
	} else if special == "七対子" {
		add("七対子", 2)
	}
	if allOutside {
		add("混老頭", 2)
	}
	suitCount := 0
	for _, yes := range suits {
		if yes {
			suitCount++
		}
	}
	if suitCount == 1 {
		if honors {
			h := 3
			if !c.menzen {
				h--
			}
			add("混一色", h)
		} else {
			h := 6
			if !c.menzen {
				h--
			}
			add("清一色", h)
		}
	}
	if han == 0 {
		return nil
	}
	dora := 0
	for _, t := range c.dora {
		dora += c.counts[t]
	}
	if dora > 0 {
		add("ドラ", dora)
	}
	if c.red > 0 {
		add("赤ドラ", c.red)
	}
	if c.menzen && (in.Riichi || in.DoubleRiichi) {
		ura := 0
		for _, t := range c.ura {
			ura += c.counts[t]
		}
		if ura > 0 {
			add("裏ドラ", ura)
		}
	}
	fuRaw, fu, details := c.fu(groups, pair, winGroup, special, pinfu, waitFu)
	s := calcScore(in.Dealer, in.Tsumo, han, fu)
	return &evalResult{yaku, han, fuRaw, fu, details, s.Total, s.Label, s.Payments, c.menzen}
}

func (c *evalContext) fu(groups []evalGroup, pair, winGroup int, special string, pinfu bool, waitFu int) (int, int, []string) {
	if special == "七対子" {
		return 25, 25, []string{"七対子: 25符"}
	}
	if pinfu && c.in.Tsumo {
		return 20, 20, []string{"平和ツモ: 20符"}
	}
	fu := 20
	details := []string{"基本符: 20符"}
	add := func(name string, n int) {
		fu += n
		if n > 0 {
			details = append(details, fmt.Sprintf("%s: %d符", name, n))
		}
	}
	if c.menzen && !c.in.Tsumo {
		add("門前ロン", 10)
	}
	if c.in.Tsumo {
		add("ツモ", 2)
	}
	add("待ち", waitFu)
	add("役牌の雀頭", 2*valuePair(pair, c.in))
	for i, g := range groups {
		if g.seq {
			continue
		}
		open := g.open || (!c.in.Tsumo && i == winGroup)
		n := 2
		name := "明刻"
		if !open {
			n *= 2
			name = "暗刻"
		}
		if g.kan {
			n *= 4
			if open {
				name = "明槓"
			} else {
				name = "暗槓"
			}
		}
		if terminal(g.tile) {
			n *= 2
			name += "（么九牌）"
		} else {
			name += "（中張牌）"
		}
		add(name, n)
	}
	totalBeforeRound := fu
	if fu == 20 && !c.menzen {
		details = append(details, "合計: 20符")
		details = append(details, "副露した20符形: 30符")
		fu = 30
	} else if fu%10 != 0 {
		rounded := (fu + 9) / 10 * 10
		details = append(details, fmt.Sprintf("合計: %d符", totalBeforeRound))
		details = append(details, fmt.Sprintf("切り上げ: %d符", rounded))
		fu = rounded
	} else {
		details = append(details, fmt.Sprintf("合計: %d符", totalBeforeRound))
	}
	return totalBeforeRound, fu, details
}

func readJSON(w http.ResponseWriter, r *http.Request, dst interface{}) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra interface{}
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("JSONが不正です")
	}
	return nil
}

func handleScore(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "POSTのみ対応しています"})
		return
	}
	var in struct {
		Dealer bool `json:"dealer"`
		Tsumo  bool `json:"tsumo"`
		Han    int  `json:"han"`
		Fu     int  `json:"fu"`
		Honba  int  `json:"honba"`
	}
	if err := readJSON(w, r, &in); err != nil || in.Honba < 0 || in.Honba > 20 {
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "入力が不正です"})
		return
	}
	_ = json.NewEncoder(w).Encode(addHonba(calcScore(in.Dealer, in.Tsumo, in.Han, in.Fu), in.Tsumo, in.Honba))
}

func handleEval(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "POSTのみ対応しています"})
		return
	}
	var in evalInput
	if err := readJSON(w, r, &in); err != nil {
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "入力が不正です"})
		return
	}
	c, err := prepareEval(in)
	if err == nil {
		var result *evalResult
		result, err = c.evaluate()
		if err == nil {
			_ = json.NewEncoder(w).Encode(result)
			return
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/score", handleScore)
	mux.HandleFunc("/api/eval", handleEval)
	mux.HandleFunc("/api/quiz", handleQuiz)
	mux.HandleFunc("/api/daily", handleDaily)
	mux.HandleFunc("/api/answer", handleAnswer)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		data, err := os.ReadFile("index.html")
		if err != nil {
			http.Error(w, "index.htmlを読み込めません", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(data)
	})
	log.Fatal(http.ListenAndServe(":8089", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})))
}
