package httpapi

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"desd-api/internal/config"
	"desd-api/internal/db"
)

func TestClassifyMultipartError(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantMsg    string
	}{
		{
			name:       "enospc direct syscall",
			err:        &multipartUploadError{stage: "write_file", storage: true, err: fmt.Errorf("write failed: %w", syscall.ENOSPC)},
			wantStatus: http.StatusInsufficientStorage,
			wantMsg:    "Temporary upload storage is full; please retry",
		},
		{
			name:       "enospc from external converter stderr",
			err:        errors.New("mutool error: exit status 1 (No space left on device)"),
			wantStatus: http.StatusInsufficientStorage,
			wantMsg:    "Temporary upload storage is full; please retry",
		},
		{
			name:       "other storage error",
			err:        &multipartUploadError{stage: "mkdir_temp", storage: true, err: syscall.EACCES},
			wantStatus: http.StatusInternalServerError,
			wantMsg:    "Failed to store uploaded files",
		},
		{
			name:       "client truncated stream",
			err:        &multipartUploadError{stage: "read_file", storage: false, err: io.ErrUnexpectedEOF},
			wantStatus: http.StatusBadRequest,
			wantMsg:    "Invalid multipart upload",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, msg := classifyMultipartError(tc.err)
			if status != tc.wantStatus || msg != tc.wantMsg {
				t.Fatalf("got (%d, %q), want (%d, %q)", status, msg, tc.wantStatus, tc.wantMsg)
			}
		})
	}
}

func TestHandleWorkerUploadStorageFailureReturns500(t *testing.T) {
	const secret = "upload-test-secret"
	store := &activityRouteStore{user: db.User{ID: 14, Username: "operador", Role: db.RoleUser, IsActive: true}}
	// Apunta SharedDataDir a un archivo regular para forzar error de almacenamiento en os.MkdirTemp.
	blockingFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blockingFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := NewServer(config.Config{JWTSecretKey: secret, SharedDataDir: blockingFile}, store, nil).Routes()
	token, err := generateJWT(secret, store.user.ID)
	if err != nil {
		t.Fatal(err)
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("task_id", "LOTE_TEST_01")
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/worker", &body)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("got status %d (%s), want %d", rec.Code, rec.Body.String(), http.StatusInternalServerError)
	}
	if len(store.events) != 1 || store.events[0].HTTPStatus != http.StatusInternalServerError {
		t.Fatalf("unexpected activity events: %+v", store.events)
	}
}

func TestHandleWorkerUploadTruncatedMultipartPreservesTaskIDInActivity(t *testing.T) {
	const secret = "upload-test-secret"
	store := &activityRouteStore{user: db.User{ID: 14, Username: "operador", Role: db.RoleUser, IsActive: true}}
	handler := NewServer(config.Config{JWTSecretKey: secret, SharedDataDir: t.TempDir()}, store, nil).Routes()
	token, err := generateJWT(secret, store.user.ID)
	if err != nil {
		t.Fatal(err)
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("task_id", "I1872_20261210_100822_b01")
	fw, err := mw.CreateFormFile("files", "doc.pdf")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("%PDF-1.4 truncated"))
	// Intencionalmente NO cerramos mw para simular un cuerpo multipart truncado.

	req := httptest.NewRequest(http.MethodPost, "/api/v1/worker", &body)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("got status %d (%s), want %d", rec.Code, rec.Body.String(), http.StatusBadRequest)
	}
	if len(store.events) != 1 {
		t.Fatalf("expected 1 activity event, got %d", len(store.events))
	}
	if store.events[0].TargetID != "I1872_20261210_100822_b01" {
		t.Fatalf("expected target_id preserved on truncated upload, got %q", store.events[0].TargetID)
	}
}

func TestParseStreamingMultipartPreservesPerFilePaths(t *testing.T) {
	srv := NewServer(config.Config{SharedDataDir: t.TempDir()}, nil, nil)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("source_path", "C:/DIGPYSSKPGN01/PGNDDHH")
	_ = mw.WriteField("file_paths", `["C:/DIGPYSSKPGN01/PGNDDHH/I1930/68070.pdf","C:/DIGPYSSKPGN01/PGNDDHH/I1952/205759.pdf"]`)

	fw1, err := mw.CreateFormFile("files", "68070.pdf")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw1.Write([]byte("pdf1"))
	fw2, err := mw.CreateFormFile("files", "205759.pdf")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw2.Write([]byte("pdf2"))
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/worker", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	_, inputs, uploadDir, err := srv.parseStreamingMultipart(req)
	if err != nil {
		t.Fatalf("parseStreamingMultipart failed: %v", err)
	}
	defer os.RemoveAll(uploadDir)

	if len(inputs) != 2 {
		t.Fatalf("expected 2 inputs, got %d", len(inputs))
	}
	if inputs[0].SourcePath != "C:/DIGPYSSKPGN01/PGNDDHH/I1930/68070.pdf" {
		t.Fatalf("unexpected inputs[0].SourcePath = %q", inputs[0].SourcePath)
	}
	if inputs[1].SourcePath != "C:/DIGPYSSKPGN01/PGNDDHH/I1952/205759.pdf" {
		t.Fatalf("unexpected inputs[1].SourcePath = %q", inputs[1].SourcePath)
	}
	c0 := db.ExtractCarpeta(inputs[0].SourcePath)
	c1 := db.ExtractCarpeta(inputs[1].SourcePath)
	if c0 == nil || *c0 != "I1930" || c1 == nil || *c1 != "I1952" {
		t.Fatalf("unexpected carpetas: %v, %v", c0, c1)
	}
}
