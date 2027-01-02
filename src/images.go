package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sync"
)

const (
	maxSourceURIBytes = 2000
	maxBodyBytes      = maxFileBytes + 64<<10 // room for the other fields and multipart headers
)

// The values of lucos_media_metadata_api's provenance tag, plus two which only apply to images.
var provenanceValues = []string{
	"7digital", "amazon", "ambiguous", "audio-software", "bandcamp", "cd-rip", "charity-auction", "download",
	"game", "itunes", "live", "newgrounds", "qobuz", "radio", "sample", "vinyl",
	"bbc-music", "self-made",
}

// Matched against the path as sent, so that encoded characters are refused.
var imagePath = regexp.MustCompile(`^/images/([0-9a-f]{64})$`)

type imageHandler struct {
	store   store
	clients map[string]client
	origin  string
	events  notifier
	// One upload at a time, which bounds the memory used by request bodies and decoding.
	uploads sync.Mutex
}

func (h *imageHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	var scope string
	switch r.Method {
	case http.MethodOptions:
		cors(w)
		w.Header().Set("Access-Control-Allow-Methods", "GET")
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodGet, http.MethodHead:
		cors(w)
		scope = "images:read"
	case http.MethodPut:
		scope = "images:write"
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT, OPTIONS")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	// Checked first, so that the response doesn't show whether an image exists.
	system, ok := authorise(w, r, h.clients, scope)
	if !ok {
		return
	}
	match := imagePath.FindStringSubmatch(r.URL.EscapedPath())
	if match == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodPut {
		h.put(w, r, match[1], system)
	} else {
		h.get(w, r, match[1])
	}
}

func imageURL(origin, sha string) string { return origin + "/images/" + sha }

func cors(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Authorization")
}

func serverError(w http.ResponseWriter, err error) {
	log.Printf("request failed: %v", err)
	http.Error(w, "Internal Server Error", http.StatusInternalServerError)
}

func (h *imageHandler) get(w http.ResponseWriter, r *http.Request, sha string) {
	var contentType string
	err := h.store.db.QueryRowContext(r.Context(), "SELECT web_content_type FROM image WHERE sha256 = ?", sha).Scan(&contentType)
	if err == sql.ErrNoRows {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	file, err := os.Open(h.store.webPath(sha))
	if err != nil {
		serverError(w, err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=31536000")
	http.ServeContent(w, r, "", info.ModTime(), file)
}

// readUpload reads the three parts of an upload, each of which must appear exactly once.
func readUpload(r *http.Request) (map[string][]byte, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, err
	}
	limits := map[string]int64{"file": maxFileBytes, "source_uri": maxSourceURIBytes, "provenance": 100}
	parts := map[string][]byte{}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			return parts, nil
		}
		if err != nil {
			return nil, err
		}
		name := part.FormName()
		limit, expected := limits[name]
		if _, repeated := parts[name]; !expected || repeated {
			return nil, errors.New("unexpected or repeated field")
		}
		content, err := io.ReadAll(io.LimitReader(part, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(content)) > limit {
			return nil, &http.MaxBytesError{Limit: limit}
		}
		parts[name] = content
	}
}

func (h *imageHandler) put(w http.ResponseWriter, r *http.Request, sha string, system string) {
	h.uploads.Lock()
	defer h.uploads.Unlock()

	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	parts, err := readUpload(r)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, "File or field too large", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		http.Error(w, "Expected multipart/form-data with the fields file, source_uri and provenance", http.StatusBadRequest)
		return
	}
	original, sourceURI, provenance := parts["file"], string(parts["source_uri"]), string(parts["provenance"])
	if len(original) == 0 || sourceURI == "" || provenance == "" {
		http.Error(w, "file, source_uri and provenance are all required", http.StatusBadRequest)
		return
	}
	if !slices.Contains(provenanceValues, provenance) {
		http.Error(w, "Unknown provenance. Use ambiguous if it isn't known", http.StatusBadRequest)
		return
	}
	if hash := sha256.Sum256(original); hex.EncodeToString(hash[:]) != sha {
		http.Error(w, "The file's SHA-256 doesn't match the ID in the URL", http.StatusBadRequest)
		return
	}
	isNew, err := h.store.add(sha, original, record{sourceURI, provenance, system})
	if errors.Is(err, errUnacceptable) {
		http.Error(w, err.Error(), http.StatusUnsupportedMediaType)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if isNew {
		h.events.imageAdded(sha, system)
		w.WriteHeader(http.StatusCreated)
	}
	json.NewEncoder(w).Encode(map[string]string{"url": imageURL(h.origin, sha)})
}
