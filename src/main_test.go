package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	writeUser, writeToken = "lucos_media_import-test", "writetoken"
	readUser, readToken   = "lucos_media_seinn-test", "readtoken"
	clientKeys            = "lucos_media_import:test=writetoken|images:write;lucos_media_seinn:test=readtoken|images:read"
)

func testServer(t *testing.T, keys string) (store, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	db, err := openDatabase(filepath.Join(dir, "images.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s, err := newStore(db, filepath.Join(dir, "files"))
	if err != nil {
		t.Fatal(err)
	}
	return s, newRouter(s, parseClientKeys(keys), "https://images.example", testNotifier(t, "http://127.0.0.1:1"))
}

func idOf(content []byte) string {
	hash := sha256.Sum256(content)
	return hex.EncodeToString(hash[:])
}

func testImage(width, height int, alpha uint8) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, color.NRGBA{uint8(x), uint8(y), 100, alpha})
		}
	}
	return img
}

func pngBytes(t *testing.T, img image.Image) []byte {
	b := &bytes.Buffer{}
	if err := png.Encode(b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func jpegBytes(t *testing.T, img image.Image) []byte {
	b := &bytes.Buffer{}
	if err := jpeg.Encode(b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func send(handler http.Handler, request *http.Request, user, token string) *httptest.ResponseRecorder {
	if user != "" {
		request.SetBasicAuth(user, token)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func upload(path string, fields map[string][]byte) *http.Request {
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	for name, value := range fields {
		part, _ := writer.CreateFormFile(name, name)
		part.Write(value)
	}
	writer.Close()
	request := httptest.NewRequest("PUT", path, body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request
}

func fields(content []byte) map[string][]byte {
	return map[string][]byte{"file": content, "source_uri": []byte("file:///music/track.mp3"), "provenance": []byte("bandcamp")}
}

func put(handler http.Handler, content []byte) *httptest.ResponseRecorder {
	return send(handler, upload("/images/"+idOf(content), fields(content)), writeUser, writeToken)
}

func get(handler http.Handler, path string) *httptest.ResponseRecorder {
	return send(handler, httptest.NewRequest("GET", path, nil), readUser, readToken)
}

func assertStatus(t *testing.T, response *httptest.ResponseRecorder, expected int) {
	t.Helper()
	if response.Code != expected {
		t.Errorf("expected %d, got %d: %s", expected, response.Code, response.Body.String())
	}
}

func assertNothingStored(t *testing.T, s store) {
	t.Helper()
	var rows int
	if err := s.db.QueryRow("SELECT (SELECT count(*) FROM image) + (SELECT count(*) FROM provenance)").Scan(&rows); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"originals", "web"} {
		entries, _ := os.ReadDir(filepath.Join(s.files, dir))
		rows += len(entries)
	}
	if rows != 0 {
		t.Errorf("expected nothing to be stored, found %d rows and files", rows)
	}
}

func TestAddingAndLoadingAnImage(t *testing.T) {
	s, handler := testServer(t, clientKeys)
	original := jpegBytes(t, testImage(1600, 800, 255))
	response := put(handler, original)
	assertStatus(t, response, 201)
	if expected := `{"url":"https://images.example/images/` + idOf(original) + `"}`; strings.TrimSpace(response.Body.String()) != expected {
		t.Errorf("unexpected body %s", response.Body)
	}
	var sourceSystem, uploadedAt string
	s.db.QueryRow("SELECT source_system, uploaded_at FROM provenance").Scan(&sourceSystem, &uploadedAt)
	if sourceSystem != "lucos_media_import" || uploadedAt == "" {
		t.Errorf("unexpected source_system %q and uploaded_at %q", sourceSystem, uploadedAt)
	}

	response = get(handler, "/images/"+idOf(original))
	assertStatus(t, response, 200)
	for header, expected := range map[string]string{
		"Content-Type":                     "image/jpeg",
		"Cache-Control":                    "private, max-age=31536000",
		"X-Content-Type-Options":           "nosniff",
		"Access-Control-Allow-Origin":      "*",
		"Access-Control-Allow-Credentials": "",
	} {
		if actual := response.Header().Get(header); actual != expected {
			t.Errorf("%s: expected %q, got %q", header, expected, actual)
		}
	}
	config, err := jpeg.DecodeConfig(response.Body)
	if err != nil || config.Width != 1000 || config.Height != 500 {
		t.Errorf("expected a 1000x500 web version, got %+v %v", config, err)
	}
}

func TestSmallImagesAreNotEnlarged(t *testing.T) {
	_, handler := testServer(t, clientKeys)
	original := jpegBytes(t, testImage(30, 20, 255))
	put(handler, original)
	config, err := jpeg.DecodeConfig(get(handler, "/images/"+idOf(original)).Body)
	if err != nil || config.Width != 30 || config.Height != 20 {
		t.Errorf("unexpected size %+v %v", config, err)
	}
}

func TestRepeatingARequestChangesNothing(t *testing.T) {
	s, handler := testServer(t, clientKeys)
	original := jpegBytes(t, testImage(30, 20, 255))
	assertStatus(t, put(handler, original), 201)
	// A marker in the web version would be overwritten if the image were decoded again.
	os.WriteFile(s.webPath(idOf(original)), []byte("marker"), 0o600)
	assertStatus(t, put(handler, original), 200)
	if content, _ := os.ReadFile(s.webPath(idOf(original))); string(content) != "marker" {
		t.Error("the image was converted again")
	}
	other := fields(original)
	other["source_uri"] = []byte("file:///music/other.mp3")
	assertStatus(t, send(handler, upload("/images/"+idOf(original), other), writeUser, writeToken), 200)
	var records int
	s.db.QueryRow("SELECT count(*) FROM provenance").Scan(&records)
	if records != 2 {
		t.Errorf("expected 2 provenance records, got %d", records)
	}
}

func TestSendingAnImageAgainRestoresALostFile(t *testing.T) {
	s, handler := testServer(t, clientKeys)
	original := jpegBytes(t, testImage(30, 20, 255))
	put(handler, original)
	os.Remove(s.webPath(idOf(original)))
	assertStatus(t, put(handler, original), 200)
	assertStatus(t, get(handler, "/images/"+idOf(original)), 200)
}

func TestIncompleteOrMismatchedUploadsStoreNothing(t *testing.T) {
	s, handler := testServer(t, clientKeys)
	original := jpegBytes(t, testImage(30, 20, 255))
	path := "/images/" + idOf(original)
	for _, missing := range []string{"file", "source_uri", "provenance"} {
		incomplete := fields(original)
		delete(incomplete, missing)
		assertStatus(t, send(handler, upload(path, incomplete), writeUser, writeToken), 400)
	}
	unknown := fields(original)
	unknown["provenance"] = []byte("somewhere")
	assertStatus(t, send(handler, upload(path, unknown), writeUser, writeToken), 400)
	long := fields(original)
	long["source_uri"] = bytes.Repeat([]byte("a"), maxSourceURIBytes+1)
	assertStatus(t, send(handler, upload(path, long), writeUser, writeToken), 413)
	assertStatus(t, send(handler, upload("/images/"+idOf([]byte("other")), fields(original)), writeUser, writeToken), 400)
	assertNothingStored(t, s)
}

func TestUnacceptableFilesAreRefused(t *testing.T) {
	s, handler := testServer(t, clientKeys)
	// A PNG header claiming more than 16 million pixels is refused before decoding.
	assertStatus(t, put(handler, pngBytes(t, image.NewGray(image.Rect(0, 0, 4001, 4000)))), 415)
	// Very thin images are refused, however few pixels they have.
	assertStatus(t, put(handler, pngBytes(t, image.NewGray(image.Rect(0, 0, 1, maxSide+1)))), 415)
	assertStatus(t, put(handler, pngBytes(t, image.NewGray(image.Rect(0, 0, maxSide+1, 1)))), 415)
	assertStatus(t, put(handler, []byte("GIF89a not really an image")), 415)
	assertStatus(t, put(handler, []byte{0, 0, 0, 0}), 415)
	assertStatus(t, put(handler, []byte("\xff\xd8\xff truncated")), 415)
	assertStatus(t, put(handler, make([]byte, maxFileBytes+1)), 413)
	assertStatus(t, put(handler, make([]byte, maxBodyBytes+1)), 413)
	assertNothingStored(t, s)
}

func TestTransparencyIsKeptAndMetadataRemoved(t *testing.T) {
	s, handler := testServer(t, clientKeys)
	transparent := pngBytes(t, testImage(1200, 1200, 128))
	put(handler, transparent)
	response := get(handler, "/images/"+idOf(transparent))
	if response.Header().Get("Content-Type") != "image/png" {
		t.Error("expected a PNG")
	}
	web, err := png.Decode(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, alpha := web.At(10, 10).RGBA(); alpha>>8 != 128 {
		t.Errorf("transparency lost: alpha %d", alpha>>8)
	}

	plain := jpegBytes(t, testImage(30, 20, 255))
	exif := append([]byte{0xff, 0xe1, 0x00, 0x14}, []byte("Exif\x00\x00SECRETCREDIT")...)
	withMetadata := append(append(append([]byte{}, plain[:2]...), exif...), plain[2:]...)
	assertStatus(t, put(handler, withMetadata), 201)
	if bytes.Contains(get(handler, "/images/"+idOf(withMetadata)).Body.Bytes(), []byte("SECRETCREDIT")) {
		t.Error("metadata was not removed from the web version")
	}
	if stored, _ := os.ReadFile(s.originalPath(idOf(withMetadata))); !bytes.Equal(stored, withMetadata) {
		t.Error("the original wasn't kept exactly")
	}
}

func TestAccessControl(t *testing.T) {
	_, handler := testServer(t, clientKeys)
	original := jpegBytes(t, testImage(30, 20, 255))
	put(handler, original)
	stored, absent := "/images/"+idOf(original), "/images/"+idOf([]byte("absent"))

	for _, credential := range [][2]string{{"", ""}, {readUser, "wrong"}, {"nobody", readToken}, {writeUser, readToken}, {readUser, readToken + "|images:read"}, {readUser, ""}} {
		existing := send(handler, httptest.NewRequest("GET", stored, nil), credential[0], credential[1])
		missing := send(handler, httptest.NewRequest("GET", absent, nil), credential[0], credential[1])
		assertStatus(t, existing, 401)
		if missing.Code != existing.Code || missing.Body.String() != existing.Body.String() {
			t.Error("the response shows whether the image exists")
		}
	}
	assertStatus(t, send(handler, httptest.NewRequest("GET", stored, nil), writeUser, writeToken), 403)
	assertStatus(t, send(handler, upload(stored, fields(original)), readUser, readToken), 403)
	assertStatus(t, send(handler, httptest.NewRequest("DELETE", stored, nil), writeUser, writeToken), 405)
}

func TestWithNoClientKeysEverythingIsRefused(t *testing.T) {
	for _, keys := range []string{"", ";", "lucos_media_seinn:test=|images:read", "garbage"} {
		_, handler := testServer(t, keys)
		for _, credential := range [][2]string{{"", ""}, {readUser, ""}, {readUser, readToken}} {
			assertStatus(t, send(handler, httptest.NewRequest("GET", "/images/"+idOf(nil), nil), credential[0], credential[1]), 401)
		}
	}
}

func TestPreflightNeedsNoKeyAndAllowsOnlyGet(t *testing.T) {
	_, handler := testServer(t, clientKeys)
	response := send(handler, httptest.NewRequest("OPTIONS", "/images/"+idOf(nil), nil), "", "")
	assertStatus(t, response, 204)
	if response.Header().Get("Access-Control-Allow-Methods") != "GET" || response.Header().Get("Access-Control-Allow-Headers") != "Authorization" ||
		response.Header().Get("Access-Control-Allow-Origin") != "*" || response.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Errorf("unexpected headers %v", response.Header())
	}
}

func TestBadlyFormedIDsAndOriginalsGet404(t *testing.T) {
	_, handler := testServer(t, clientKeys)
	original := jpegBytes(t, testImage(30, 20, 255))
	put(handler, original)
	id := idOf(original)
	encoded := id[:63] + "%" + hex.EncodeToString([]byte(id[63:]))
	for _, path := range []string{
		"/images/", "/images/" + strings.ToUpper(id), "/images/" + id[:63], "/images/" + id + "0", "/images/" + encoded,
		"/images/" + id + "/", "/images/" + id + "/original", "/images/..%2Foriginals%2F" + id,
		"/originals/" + id, "/images/originals/" + id, "/" + id,
	} {
		if response := get(handler, path); response.Code != 404 {
			t.Errorf("%s: expected 404, got %d", path, response.Code)
		}
	}
}

func TestInfoReportsProblemsAsCounts(t *testing.T) {
	s, handler := testServer(t, clientKeys)
	original := jpegBytes(t, testImage(30, 20, 255))
	put(handler, original)
	info := func() (map[string]check, string) {
		response := get(handler, "/_info")
		var parsed struct{ Checks map[string]check }
		if err := json.Unmarshal(response.Body.Bytes(), &parsed); err != nil {
			t.Fatal(err)
		}
		return parsed.Checks, response.Body.String()
	}
	checks, _ := info()
	for name, check := range checks {
		if !check.OK {
			t.Errorf("expected %s to pass", name)
		}
		if check.FailThreshold != 2 {
			t.Errorf("expected %s to have a failThreshold of 2", name)
		}
	}
	s.db.Exec("DELETE FROM provenance")
	os.Remove(s.originalPath(idOf(original)))
	checks, body := info()
	if checks["provenance"].OK || checks["files"].OK || checks["files"].Debug != "1 found" {
		t.Errorf("expected problems to be reported: %s", body)
	}
	if strings.Contains(body, idOf(original)) || strings.Contains(body, s.files) {
		t.Errorf("/_info must only give counts: %s", body)
	}
	expired, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	if _, _, err := s.problems(expired); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "(database ") {
		t.Errorf("expected a timeout saying where the time went, got %v", err)
	}
	s.db.Close()
	checks, _ = info()
	for name, check := range checks {
		if check.OK || check.FailThreshold != 2 {
			t.Errorf("expected %s to fail, with a failThreshold of 2, once the database is closed", name)
		}
	}
}

func TestAnImageCanBeLoadedWhileAnotherIsBeingSaved(t *testing.T) {
	s, handler := testServer(t, clientKeys)
	original := jpegBytes(t, testImage(30, 20, 255))
	assertStatus(t, put(handler, original), 201)
	var path string
	if err := s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&path); err != nil {
		t.Fatal(err)
	}
	other, err := openDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	saving, err := other.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer saving.Close()
	// An exclusive transaction holds the lock which a save takes while writing to disk.
	for _, statement := range []string{"BEGIN EXCLUSIVE", "INSERT INTO image VALUES ('part-saved', 'image/png')"} {
		if _, err := saving.ExecContext(context.Background(), statement); err != nil {
			t.Fatal(err)
		}
	}
	assertStatus(t, get(handler, "/images/"+idOf(original)), 200)
}
