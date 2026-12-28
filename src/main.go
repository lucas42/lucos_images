package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const databasePath = "/var/lib/images/db/images.sqlite"

type check struct {
	OK         bool   `json:"ok"`
	TechDetail string `json:"techDetail"`
}

func openDatabase(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=busy_timeout(200)")
	if err != nil {
		return nil, err
	}
	// Writing a header value creates the file, so /_info has something to read.
	if _, err := db.Exec("PRAGMA user_version = 0"); err != nil {
		return nil, err
	}
	return db, nil
}

func databaseReadable(ctx context.Context, db *sql.DB) bool {
	// Monitoring gives /_info one second in total.
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master").Scan(&count); err != nil {
		log.Printf("database read failed: %v", err)
		return false
	}
	return true
}

func infoHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		info := map[string]any{
			"system": os.Getenv("SYSTEM"),
			"title":  "Images",
			"checks": map[string]check{
				"database": {OK: databaseReadable(r.Context(), db), TechDetail: "Whether the SQLite database can be read"},
			},
			"metrics": map[string]any{},
			"ci":      map[string]string{"circle": "gh/lucas42/lucos_images"},
		}
		if version := os.Getenv("VERSION"); version != "" { // lucos_repos: noenv VERSION
			info["version"] = version
		}
		json.NewEncoder(w).Encode(info)
	}
}

// healthcheck is run by Docker inside the container, as the image has no shell or wget.
func healthcheck(port string) int {
	client := http.Client{Timeout: 3 * time.Second}
	response, err := client.Get("http://127.0.0.1:" + port + "/_info")
	if err != nil {
		log.Print(err)
		return 1
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		log.Fatal("PORT environment variable not set")
	}
	if len(os.Args) > 1 && os.Args[1] == "--healthcheck" {
		os.Exit(healthcheck(port))
	}
	db, err := openDatabase(databasePath)
	if err != nil {
		log.Fatalf("cannot open database: %v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /_info", infoHandler(db))
	server := &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	log.Printf("listening on port %s", port)
	log.Fatal(server.ListenAndServe())
}
