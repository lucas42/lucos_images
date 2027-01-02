package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const (
	databasePath = "/var/lib/images/db/images.sqlite"
	filesPath    = "/var/lib/images/files"
)

type check struct {
	OK            bool   `json:"ok"`
	TechDetail    string `json:"techDetail"`
	Debug         string `json:"debug,omitempty"`
	FailThreshold int    `json:"failThreshold,omitempty"`
}

func openDatabase(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=busy_timeout(200)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	// Writing a header value creates the file, so /_info has something to read.
	if _, err := db.Exec("PRAGMA user_version = 0"); err != nil {
		return nil, err
	}
	return db, nil
}

func openStore() (store, error) {
	db, err := openDatabase(databasePath)
	if err != nil {
		return store{}, fmt.Errorf("cannot open database: %w", err)
	}
	images, err := newStore(db, filesPath)
	if err != nil {
		return store{}, fmt.Errorf("cannot set up storage: %w", err)
	}
	return images, nil
}

func infoHandler(s store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		noProvenance, missingFiles, err := s.problems(r.Context())
		if err != nil {
			log.Printf("database read failed: %v", err)
		}
		// One slow read shouldn't alert, so each check has to fail twice in a row.
		countCheck := func(count int, techDetail string) check {
			if err != nil {
				return check{OK: false, TechDetail: techDetail, Debug: "could not be checked", FailThreshold: 2}
			}
			return check{OK: count == 0, TechDetail: techDetail, Debug: fmt.Sprintf("%d found", count), FailThreshold: 2}
		}
		info := map[string]any{
			"system": os.Getenv("SYSTEM"),
			"title":  "Images",
			"checks": map[string]check{
				"database":   {OK: err == nil, TechDetail: "Whether the SQLite database can be read", FailThreshold: 2},
				"provenance": countCheck(noProvenance, "Images with no provenance record"),
				"files":      countCheck(missingFiles, "Original or web version files which are missing"),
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

func newRouter(s store, clients map[string]client, origin string, events loganne) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /_info", infoHandler(s))
	mux.Handle("/images/", &imageHandler{store: s, clients: clients, origin: origin, events: events})
	return mux
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		log.Fatal("PORT environment variable not set")
	}
	if len(os.Args) > 1 && os.Args[1] == "--healthcheck" {
		os.Exit(healthcheck(port))
	}
	events, err := loganneFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	if len(os.Args) > 1 && os.Args[1] == "--delete" {
		if err := deleteImage(os.Args[2:], openStore, events); err != nil {
			log.Fatal(err)
		}
		log.Print("image removed")
		return
	}
	images, err := openStore()
	if err != nil {
		log.Fatal(err)
	}
	if events.endpoint == "" {
		log.Print("LOGANNE_ENDPOINT isn't set, so no events will be sent")
	}
	clients := parseClientKeys(os.Getenv("CLIENT_KEYS"))
	if len(clients) == 0 {
		log.Print("no usable CLIENT_KEYS, so every request for an image will be refused")
	}
	mux := newRouter(images, clients, events.origin, events)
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
