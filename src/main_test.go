package main

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestInfoReportsWhetherDatabaseCanBeRead(t *testing.T) {
	db, err := openDatabase(filepath.Join(t.TempDir(), "images.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	databaseOK := func() bool {
		response := httptest.NewRecorder()
		infoHandler(db)(response, httptest.NewRequest("GET", "/_info", nil))
		var info struct{ Checks map[string]check }
		if err := json.Unmarshal(response.Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		return info.Checks["database"].OK
	}
	if !databaseOK() {
		t.Error("expected the database check to pass")
	}
	db.Close()
	if databaseOK() {
		t.Error("expected the database check to fail once the database is closed")
	}
}
