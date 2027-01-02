package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const loganneKey = "test-loganne-key"

// testNotifier configures a client as main does, pointing at endpoint.
func testNotifier(t *testing.T, endpoint string) notifier {
	t.Helper()
	t.Setenv("SYSTEM", "lucos_images")
	t.Setenv("LOGANNE_ENDPOINT", endpoint)
	t.Setenv("KEY_LUCOS_LOGANNE", loganneKey)
	t.Setenv("APP_ORIGIN", "https://images.example")
	events, err := notifierFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	return events
}

// fakeLoganne records the events it receives.
func fakeLoganne(t *testing.T, status int) (notifier, chan map[string]string) {
	received := make(chan map[string]string, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var event map[string]string
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %v", r.Method, err)
		}
		if authorization := r.Header.Get("Authorization"); authorization != "Bearer "+loganneKey {
			t.Errorf("unexpected Authorization header %q", authorization)
		}
		received <- event
		w.WriteHeader(status)
	}))
	t.Cleanup(server.Close)
	return testNotifier(t, server.URL), received
}

func assertEvent(t *testing.T, received chan map[string]string, expected map[string]string) {
	t.Helper()
	select {
	case event := <-received:
		actual, _ := json.Marshal(event)
		wanted, _ := json.Marshal(expected)
		if string(actual) != string(wanted) {
			t.Errorf("expected %s, got %s", wanted, actual)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no event received")
	}
}

func assertNoEvent(t *testing.T, received chan map[string]string) {
	t.Helper()
	select {
	case event := <-received:
		t.Errorf("unexpected event %v", event)
	case <-time.After(200 * time.Millisecond):
	}
}

func loganneServer(t *testing.T, events notifier) (store, http.Handler) {
	s, _ := testServer(t, clientKeys)
	return s, newRouter(s, parseClientKeys(clientKeys), "https://images.example", events)
}

func event(eventType, humanReadable, level, sha string) map[string]string {
	return map[string]string{"source": "lucos_images", "type": eventType, "humanReadable": humanReadable, "level": level, "imageUrl": "https://images.example/images/" + sha}
}

func TestAddingAnImageSendsOneEvent(t *testing.T) {
	events, received := fakeLoganne(t, 202)
	s, handler := loganneServer(t, events)
	original := jpegBytes(t, testImage(30, 20, 255))
	assertStatus(t, put(handler, original), 201)
	assertEvent(t, received, event("imageAdded", "Image added by lucos_media_import", "detail", idOf(original)))

	// Neither new provenance nor restoring a lost file adds the image again
	other := fields(original)
	other["source_uri"] = []byte("file:///music/other.mp3")
	assertStatus(t, send(handler, upload("/images/"+idOf(original), other), writeUser, writeToken), 200)
	os.Remove(s.webPath(idOf(original)))
	assertStatus(t, put(handler, original), 200)
	assertStatus(t, put(handler, []byte("not an image")), 415)
	assertNoEvent(t, received)
}

func TestUploadsWorkWhileLoganneIsDown(t *testing.T) {
	release := make(chan struct{})
	hanging := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer hanging.Close()
	defer close(release)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	for _, endpoint := range []string{hanging.URL, gone.URL, "not a url"} {
		_, handler := loganneServer(t, testNotifier(t, endpoint))
		start := time.Now()
		assertStatus(t, put(handler, jpegBytes(t, testImage(30, 20, 255))), 201)
		if taken := time.Since(start); taken > 2*time.Second {
			t.Errorf("%q: upload took %s", endpoint, taken)
		}
	}
}

func TestDeletingAnImage(t *testing.T) {
	events, received := fakeLoganne(t, 202)
	s, handler := testServer(t, clientKeys)
	open := func() (store, error) { return s, nil }
	original, kept := jpegBytes(t, testImage(30, 20, 255)), jpegBytes(t, testImage(31, 20, 255))
	put(handler, original)
	put(handler, kept)

	if err := deleteImage([]string{idOf(original)}, open, events); err != nil {
		t.Fatal(err)
	}
	assertEvent(t, received, event("imageDeleted", "Image removed", "routine", idOf(original)))
	assertStatus(t, get(handler, "/images/"+idOf(original)), 404)
	if exists(s.originalPath(idOf(original))) || exists(s.webPath(idOf(original))) {
		t.Error("files were left behind")
	}
	if noProvenance, missing, err := s.problems(t.Context()); noProvenance != 0 || missing != 0 || err != nil {
		t.Error("expected no problems", noProvenance, missing, err)
	}
	var records int
	s.db.QueryRow("SELECT count(*) FROM provenance").Scan(&records)
	if records != 1 {
		t.Errorf("expected only the other image's provenance, got %d records", records)
	}
	assertStatus(t, get(handler, "/images/"+idOf(kept)), 200)

	// Already gone: succeeds and sends the event again
	if err := deleteImage([]string{idOf(original)}, open, events); err != nil {
		t.Fatal(err)
	}
	assertEvent(t, received, event("imageDeleted", "Image removed", "routine", idOf(original)))
}

func TestDeletingWithAnInvalidIDDoesNothing(t *testing.T) {
	events, received := fakeLoganne(t, 202)
	open := func() (store, error) {
		t.Error("the database shouldn't be opened")
		return store{}, nil
	}
	id := idOf(nil)
	for _, args := range [][]string{{}, {""}, {id[:63]}, {id + "0"}, {"../" + id[:61]}, {"ABC" + id[3:]}, {id, id}} {
		if deleteImage(args, open, events) == nil {
			t.Errorf("expected %q to be refused", args)
		}
	}
	assertNoEvent(t, received)
}

func TestDeletingWhileLoganneIsDownFails(t *testing.T) {
	redirecting := httptest.NewServer(http.RedirectHandler("/elsewhere", http.StatusFound))
	defer redirecting.Close()
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer failing.Close()
	for _, endpoint := range []string{failing.URL, redirecting.URL, gone.URL} {
		s, handler := testServer(t, clientKeys)
		original := jpegBytes(t, testImage(30, 20, 255))
		put(handler, original)
		err := deleteImage([]string{idOf(original)}, func() (store, error) { return s, nil }, testNotifier(t, endpoint))
		if err == nil {
			t.Errorf("%s: expected an error", endpoint)
		}
		assertStatus(t, get(handler, "/images/"+idOf(original)), 404)
	}
}

func TestEveryLoganneVariableIsRequired(t *testing.T) {
	for _, name := range []string{"SYSTEM", "LOGANNE_ENDPOINT", "KEY_LUCOS_LOGANNE"} {
		testNotifier(t, "http://127.0.0.1:1")
		t.Setenv(name, "")
		if _, err := notifierFromEnv(); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("expected an error naming %s, got %v", name, err)
		}
	}
}
