// package main 麻雀アプリのデイリー解答記録
package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// DailyRecord 当日の記録
type DailyRecord struct {
	Date      string `json:"date"`
	Answered  int    `json:"answered"`
	Correct   int    `json:"correct"`
	Goal      int    `json:"goal"`
	Remaining int    `json:"remaining"`
}

var (
	filePath    = filepath.Join("daily-data.json")
	recordMutex sync.Mutex
)

// handleDaily GET で当日の記録を返す
func handleDaily(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	record, err := loadRecord()
	if err != nil {
		record = &DailyRecord{
			Date:      time.Now().In(time.FixedZone("Asia/Tokyo", 9*3600)).Format("2006-01-02"),
			Answered:  0,
			Correct:   0,
			Goal:      10,
			Remaining: 10,
		}
	}

	if record.Date != time.Now().In(time.FixedZone("Asia/Tokyo", 9*3600)).Format("2006-01-02") {
		record = &DailyRecord{
			Date:      time.Now().In(time.FixedZone("Asia/Tokyo", 9*3600)).Format("2006-01-02"),
			Answered:  0,
			Correct:   0,
			Goal:      10,
			Remaining: 10,
		}
	}

	updateDailyGoal(record)

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(record)
}

// handleAnswer POST で解答を受け取り、記録を更新
func handleAnswer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	var input struct {
		Correct bool   `json:"correct"`
		Mode    string `json:"mode"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}

	recordMutex.Lock()
	defer recordMutex.Unlock()

	record, err := loadRecord()
	if err != nil {
		record = &DailyRecord{
			Date:      time.Now().In(time.FixedZone("Asia/Tokyo", 9*3600)).Format("2006-01-02"),
			Answered:  0,
			Correct:   0,
			Goal:      10,
			Remaining: 10,
		}
	}

	now := time.Now()
	if record.Date != now.In(time.FixedZone("Asia/Tokyo", 9*3600)).Format("2006-01-02") {
		record = &DailyRecord{
			Date:      now.In(time.FixedZone("Asia/Tokyo", 9*3600)).Format("2006-01-02"),
			Answered:  0,
			Correct:   0,
			Goal:      10,
			Remaining: 10,
		}
	}

	record.Answered++
	if input.Correct {
		record.Correct++
	}
	updateDailyGoal(record)

	if err := saveRecord(record); err != nil {
		http.Error(w, "Failed to save", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(record)
}

// updateDailyGoal 目標と残りの解答数を更新する
func updateDailyGoal(record *DailyRecord) {
	record.Goal = 10
	record.Remaining = record.Goal - record.Answered
	if record.Remaining < 0 {
		record.Remaining = 0
	}
}

// loadRecord 永続化された記録を読み込む
func loadRecord() (*DailyRecord, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, os.ErrNotExist
		}
		return nil, err
	}

	var record DailyRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, err
	}

	return &record, nil
}

// saveRecord 記録を永続化ファイルに保存（原子書き込み）
func saveRecord(record *DailyRecord) error {
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	tmpFile, err := os.CreateTemp(dir, ".daily-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()

	data, err := json.Marshal(record)
	if err != nil {
		tmpFile.Close()
		os.Remove(tmpPath)
		return err
	}

	if _, err := tmpFile.Write(data); err != nil {
		tmpFile.Close()
		os.Remove(tmpPath)
		return err
	}

	if err := tmpFile.Sync(); err != nil {
		tmpFile.Close()
		os.Remove(tmpPath)
		return err
	}

	if err := tmpFile.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}

	if err := os.Rename(tmpPath, filePath); err != nil {
		os.Remove(tmpPath)
		return err
	}

	return nil
}
