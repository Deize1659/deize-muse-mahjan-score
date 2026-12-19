// package main は麻雀の点数計算モジュールです
package main

// ScoreResult は点数計算結果の型です
type ScoreResult struct {
	Total    int            `json:"total"`
	Label    string         `json:"label"`
	Payments map[string]int `json:"payments"`
}

// addHonba は本場分を合計と各支払いに加算します。
func addHonba(score ScoreResult, tsumo bool, honba int) ScoreResult {
	if len(score.Payments) == 0 {
		return score
	}
	score.Total += 300 * honba
	for key := range score.Payments {
		if tsumo {
			score.Payments[key] += 100 * honba
		} else {
			score.Payments[key] += 300 * honba
		}
	}
	return score
}

// calcScore は麻雀の点数を計算する関数です
// dealer: 親（dealer）かどうか
// tsumo: ツモ牌かどうか
// han: 飜数
// fu: 符数
func calcScore(dealer bool, tsumo bool, han int, fu int) ScoreResult {
	// han<=0 や fu<=0 の場合は 0 点
	if han <= 0 || fu <= 0 {
		return ScoreResult{
			Total:    0,
			Label:    "",
			Payments: map[string]int{},
		}
	}

	// 満貫以上は基本点を直接設定し、不要なシフトや乗算を避ける。
	var basicScore int
	var label string
	switch {
	case han >= 52:
		basicScore, label = 32000, "四倍役満"
	case han >= 39:
		basicScore, label = 24000, "トリプル役満"
	case han >= 26:
		basicScore, label = 16000, "ダブル役満"
	case han >= 13:
		basicScore, label = 8000, "役満"
	case han >= 11:
		basicScore, label = 6000, "三倍満"
	case han >= 8:
		basicScore, label = 4000, "倍満"
	case han >= 6:
		basicScore, label = 3000, "跳満"
	case han >= 5 || (han == 4 && fu == 30) || (han == 3 && fu == 60):
		// 5飜および切り上げ満貫
		basicScore, label = 2000, "満貫"
	default:
		multiplier := 1 << (han + 2)
		if fu >= (2000+multiplier-1)/multiplier {
			// 乗算前に判定して、符が大きい場合のオーバーフローを防ぐ。
			basicScore, label = 2000, "満貫"
		} else {
			basicScore = fu * multiplier
		}
	}

	// ロンの場合
	if !tsumo {
		var amount int
		if dealer {
			// 親ロン：基本点 * 6 を 100 点単位で切り上げ
			amount = (basicScore*6 + 99) / 100 * 100
		} else {
			// 子ロン：基本点 * 4 を 100 点単位で切り上げ
			amount = (basicScore*4 + 99) / 100 * 100
		}

		return ScoreResult{
			Total:    amount,
			Label:    label,
			Payments: map[string]int{"ron": amount},
		}
	}

	// ツモの場合
	var dealerPay, nonDealerPay, allPay int

	if dealer {
		// 親ツモ：全員が基本点 * 2 を 100 点単位で切り上げを支払う
		allPay = (basicScore*2 + 99) / 100 * 100
		return ScoreResult{
			Total:    allPay * 3,
			Label:    label,
			Payments: map[string]int{"all": allPay},
		}
	}

	// 子ツモの場合
	dealerPay = (basicScore*2 + 99) / 100 * 100  // 親の支払い
	nonDealerPay = (basicScore + 99) / 100 * 100 // 子の支払い（基本点 * 1 を切り上げ）

	return ScoreResult{
		Total:    dealerPay + nonDealerPay*2,
		Label:    label,
		Payments: map[string]int{"dealerPay": dealerPay, "nonDealerPay": nonDealerPay},
	}
}
