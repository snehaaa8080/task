package main

import (
	"bufio"
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

type Job struct {
	ID        string
	Completed bool
}

var (
	jobs    = make(map[string]*Job)
	jobsMu  sync.Mutex
	dataDir = "data"
)

var emailRegex = regexp.MustCompile(`^[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}$`)

func main() {
	if err := os.MkdirAll(dataDir, os.ModePerm); err != nil {
		log.Fatalf("failed to create data directory: %v", err)
	}

	http.HandleFunc("/API/upload", uploadHandler)
	http.HandleFunc("/API/download/", downloadHandler)

	log.Printf("server listening on :8080 (data dir: %s)", dataDir)
	log.Fatal(http.ListenAndServe(":8080", nil))
}

func uploadHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	file, _, err := r.FormFile("file")
	if err != nil {
		http.Error(w, `{"error":"missing file field 'file'"}`, http.StatusBadRequest)
		return
	}
	defer file.Close()

	id := generateID()
	job := &Job{ID: id, Completed: false}

	jobsMu.Lock()
	jobs[id] = job
	jobsMu.Unlock()

	// Process in background
	go func(id string, file multipart.File) {
		defer file.Close()
		if err := processCSV(id, file); err != nil {
			log.Printf("failed to process file %s: %v", id, err)
			return
		}
		jobsMu.Lock()
		job.Completed = true
		jobsMu.Unlock()
	}(id, file)

	// ✅ return both ID and download link
	resp := map[string]string{
		"id":   id,
		"link": "http://localhost:8080/API/download/" + id,
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func downloadHandler(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/API/download/")
	jobsMu.Lock()
	job, exists := jobs[id]
	jobsMu.Unlock()

	if !exists {
		http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
		return
	}
	if !job.Completed {
		http.Error(w, "job still in progress", http.StatusLocked) // 423
		return
	}

	filePath := filepath.Join(dataDir, id+".csv")

	// ✅ Serve as downloadable blob
	w.Header().Set("Content-Disposition", "attachment; filename=\""+id+".csv\"")
	w.Header().Set("Content-Type", "text/csv")
	http.ServeFile(w, r, filePath)
}

func processCSV(id string, file multipart.File) error {
	reader := csv.NewReader(bufio.NewReader(file))
	records, err := reader.ReadAll()
	if err != nil {
		return err
	}

	if len(records) == 0 {
		return errors.New("empty csv")
	}

	// Add "flag" header
	records[0] = append(records[0], "flag")

	for i := 1; i < len(records); i++ {
		row := records[i]
		if len(strings.TrimSpace(strings.Join(row, ""))) == 0 {
			continue // skip empty rows
		}

		hasEmail := false
		for _, field := range row {
			if emailRegex.MatchString(strings.TrimSpace(field)) {
				hasEmail = true
				break
			}
		}
		row = append(row, boolToString(hasEmail))
		records[i] = row
	}

	outPath := filepath.Join(dataDir, id+".csv")
	outFile, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer outFile.Close()

	writer := csv.NewWriter(outFile)
	if err := writer.WriteAll(records); err != nil {
		return err
	}
	writer.Flush()
	return nil
}

func generateID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		log.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func boolToString(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
