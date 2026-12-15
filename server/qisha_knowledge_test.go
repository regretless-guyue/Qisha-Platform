package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestKnowledgeStoreCRUDSearchAndPersistence(t *testing.T) {
	dir := t.TempDir()
	store, err := newKnowledgeStore(dir)
	if err != nil {
		t.Fatalf("newKnowledgeStore: %v", err)
	}
	if got := len(store.List("", "")); got < 10 {
		t.Fatalf("builtin knowledge entries = %d, want curated set", got)
	}
	if hits := store.Search("sql", "", 5); len(hits) == 0 || hits[0].Category != "注入" {
		t.Fatalf("search sql should rank SQL injection first, got %#v", hits)
	}

	imported, skipped, added, err := store.Add([]knowledgeInput{{
		Title: "单元测试笔记", Category: "测试", Tags: []string{"unit", "unit", "demo"},
		Content: "自定义知识正文", Source: "unit-test",
	}})
	if err != nil || imported != 1 || skipped != 0 || len(added) != 1 {
		t.Fatalf("Add = %d %d %d err=%v", imported, skipped, len(added), err)
	}
	if len(added[0].Tags) != 2 {
		t.Fatalf("tags should be deduplicated, got %#v", added[0].Tags)
	}
	if imported, skipped, _, err = store.Add([]knowledgeInput{{
		Title: "单元测试笔记", Category: "测试", Content: "自定义知识正文",
	}}); err != nil || imported != 0 || skipped != 1 {
		t.Fatalf("duplicate Add = %d %d err=%v", imported, skipped, err)
	}
	if _, _, _, err := store.Add([]knowledgeInput{{Title: "ok", Content: "a"}, {Title: "", Content: "bad"}}); err == nil {
		t.Fatal("invalid item in batch should fail the whole import")
	}
	if hits := store.List("测试", "自定义"); len(hits) != 1 {
		t.Fatalf("list custom entry = %d, want 1", len(hits))
	}

	reloaded, err := newKnowledgeStore(dir)
	if err != nil {
		t.Fatalf("reload store: %v", err)
	}
	if hits := reloaded.Search("自定义知识正文", "", 5); len(hits) != 1 || hits[0].Title != "单元测试笔记" {
		t.Fatalf("persisted entry missing after reload: %#v", hits)
	}
	if err := reloaded.Delete("builtin-sqli"); err == nil {
		t.Fatal("builtin entries must not be deletable")
	}
	if err := reloaded.Delete(added[0].ID); err != nil {
		t.Fatalf("delete custom entry: %v", err)
	}
	if len(reloaded.List("测试", "")) != 0 {
		t.Fatal("deleted custom entry still listed")
	}
}

func TestQishaKnowledgeHTTPImportListDeleteAndJSONL(t *testing.T) {
	_, _, mux := newTestQishaServer(t)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/qisha/knowledge", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET knowledge = %d: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Items []KnowledgeEntry `json:"items"`
		Stats map[string]any   `json:"stats"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Items) < 10 || list.Stats["total"] == nil {
		t.Fatalf("unexpected knowledge list: %+v", list)
	}

	body := `[{"title":"HTTP 导入条目","category":"测试","tags":["http"],"content":"HTTP 导入正文"},{"title":"第二条","category":"测试","content":"second body"}]`
	req := httptest.NewRequest(http.MethodPost, "/api/qisha/knowledge", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST knowledge = %d: %s", rec.Code, rec.Body.String())
	}
	var imported struct {
		Imported int              `json:"imported"`
		Items    []KnowledgeEntry `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &imported); err != nil {
		t.Fatalf("decode import: %v", err)
	}
	if imported.Imported != 2 || len(imported.Items) != 2 {
		t.Fatalf("unexpected import result: %+v", imported)
	}

	// Re-importing the same items should skip duplicates.
	req = httptest.NewRequest(http.MethodPost, "/api/qisha/knowledge", strings.NewReader(body))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var duplicate struct {
		Imported int `json:"imported"`
		Skipped  int `json:"skipped"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &duplicate)
	if duplicate.Imported != 0 || duplicate.Skipped != 2 {
		t.Fatalf("duplicate import = %+v", duplicate)
	}

	// JSONL import.
	jsonl := "{\"title\":\"JSONL 条目\",\"content\":\"line one\"}\n{\"title\":\"JSONL 二\",\"content\":\"line two\"}\n"
	req = httptest.NewRequest(http.MethodPost, "/api/qisha/knowledge?format=jsonl", strings.NewReader(jsonl))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST jsonl = %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/qisha/knowledge?q=HTTP%20%E5%AF%BC%E5%85%A5", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "HTTP 导入条目") {
		t.Fatalf("filtered list missing imported entry: %s", rec.Body.String())
	}

	id := imported.Items[0].ID
	req = httptest.NewRequest(http.MethodDelete, "/api/qisha/knowledge/"+id, nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE knowledge = %d: %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodDelete, "/api/qisha/knowledge/"+id, nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second DELETE = %d, want 404", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/qisha/knowledge", strings.NewReader(`[{"title":"x"}]`))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid import = %d, want 400: %s", rec.Code, rec.Body.String())
	}

	// Builtin entries are readonly through the HTTP delete route.
	req = httptest.NewRequest(http.MethodDelete, "/api/qisha/knowledge/builtin-sqli", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("builtin DELETE = %d, want 400", rec.Code)
	}
}

func TestParseKnowledgeImportRejectsMalformedInput(t *testing.T) {
	if _, err := parseKnowledgeImport([]byte(`not json`), ""); err == nil {
		t.Fatal("invalid JSON should be rejected")
	}
	if _, err := parseKnowledgeImport([]byte("{bad jsonl}\n"), "jsonl"); err == nil {
		t.Fatal("invalid JSONL line should be rejected")
	}
	inputs, err := parseKnowledgeImport([]byte(`{"title":"t","content":"c","tags":"a,b"} `), "")
	if err != nil || len(inputs) != 1 || fmt.Sprint(inputs[0].Tags) != "[a b]" {
		t.Fatalf("single object/tags string parse = %#v err=%v", inputs, err)
	}
	if _, _, _, err := (&knowledgeStore{}).Add(inputs[:0]); err == nil {
		t.Fatal("empty import should fail")
	}
}
