package errreport

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getsentry/sentry-go"
)

func TestMiddlewareReportsServerErrorsAndPanics(t *testing.T) {
	transport := &sentry.MockTransport{}
	if err := sentry.Init(sentry.ClientOptions{Dsn: "https://key@example.invalid/1", Transport: transport}); err != nil {
		t.Fatal(err)
	}
	enabled = true
	defer func() { enabled = false }()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /fail/{id}", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "db caída", http.StatusInternalServerError)
	})
	mux.HandleFunc("GET /missing", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no existe", http.StatusNotFound)
	})
	mux.HandleFunc("GET /panic", func(w http.ResponseWriter, r *http.Request) { panic("boom") })
	handler := Middleware(mux)

	for _, path := range []string{"/fail/7", "/missing"} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("el pánico no se volvió a lanzar")
			}
		}()
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/panic", nil))
	}()
	sentry.Flush(0)

	events := transport.Events()
	if len(events) != 2 {
		t.Fatalf("eventos: %d, se esperaban 2 (500 y pánico)", len(events))
	}
	if msg := events[0].Message; !strings.Contains(msg, "HTTP 500 GET /fail/{id}: db caída") {
		t.Errorf("mensaje del 500: %q", msg)
	}
	if events[0].Tags["http.route"] != "GET /fail/{id}" {
		t.Errorf("ruta: %q", events[0].Tags["http.route"])
	}
	if events[1].Message != "boom" {
		t.Errorf("mensaje del pánico: %q", events[1].Message)
	}
}
