// Package errreport envía errores a GlitchTip mediante el SDK de Sentry. Sin
// SENTRY_DSN no se inicializa y todas sus funciones son inocuas.
package errreport

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
	sentryhttp "github.com/getsentry/sentry-go/http"
)

const flushTimeout = 2 * time.Second

var enabled bool

// Init configura el SDK a partir de SENTRY_DSN, SENTRY_ENVIRONMENT y
// SENTRY_TRACES_SAMPLE_RATE. Un DSN inválido no detiene la API.
func Init(service string) {
	dsn := strings.TrimSpace(os.Getenv("SENTRY_DSN"))
	if dsn == "" {
		return
	}
	rate, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv("SENTRY_TRACES_SAMPLE_RATE")), 64)
	if err != nil {
		rate = 0.01
	}
	environment := strings.TrimSpace(os.Getenv("SENTRY_ENVIRONMENT"))
	if environment == "" {
		environment = "production"
	}
	if err := sentry.Init(sentry.ClientOptions{
		Dsn:              dsn,
		Environment:      environment,
		ServerName:       service,
		TracesSampleRate: rate,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "[errreport] GlitchTip desactivado: %v\n", err)
		return
	}
	sentry.ConfigureScope(func(scope *sentry.Scope) { scope.SetTag("service", service) })
	enabled = true
	fmt.Printf("[errreport] Reporte de errores a GlitchTip activo (%s)\n", environment)
}

// Flush espera a que se envíen los eventos pendientes; llamar antes de salir.
func Flush() {
	if enabled {
		sentry.Flush(flushTimeout)
	}
}

// Capture reporta err con etiquetas opcionales en pares clave, valor.
func Capture(err error, tags ...string) {
	if !enabled || err == nil {
		return
	}
	sentry.WithScope(func(scope *sentry.Scope) {
		for i := 0; i+1 < len(tags); i += 2 {
			scope.SetTag(tags[i], tags[i+1])
		}
		sentry.CaptureException(err)
	})
}

// Fatal reporta err y espera a su envío; para errores tras los que el proceso termina.
func Fatal(err error, tags ...string) {
	Capture(err, tags...)
	Flush()
}

// Middleware reporta los pánicos de los handlers y las respuestas 5xx con el
// mensaje de error devuelto al cliente.
func Middleware(next http.Handler) http.Handler {
	if !enabled {
		return next
	}
	recovering := sentryhttp.New(sentryhttp.Options{Repanic: true})
	return recovering.Handle(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		if rec.status < http.StatusInternalServerError {
			return
		}
		hub := sentry.GetHubFromContext(r.Context())
		if hub == nil {
			hub = sentry.CurrentHub()
		}
		hub.WithScope(func(scope *sentry.Scope) {
			scope.SetTag("http.status", strconv.Itoa(rec.status))
			scope.SetTag("http.route", r.Pattern)
			scope.SetContext("response", sentry.Context{"body": rec.body.String()})
			hub.CaptureMessage(fmt.Sprintf("HTTP %d %s: %s", rec.status, routeName(r),
				strings.TrimSpace(rec.body.String())))
		})
	}))
}

// routeName usa el patrón de la ruta (por ejemplo "GET /api/v1/task/{task_id}")
// para que GlitchTip agrupe los errores por endpoint y no por cada ID.
func routeName(r *http.Request) string {
	if r.Pattern != "" {
		return r.Pattern
	}
	return r.Method + " " + r.URL.Path
}

// statusRecorder guarda el estado y, en respuestas 5xx, los primeros bytes del cuerpo.
type statusRecorder struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

const maxRecordedBody = 2048

func (w *statusRecorder) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusRecorder) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if w.status >= http.StatusInternalServerError && w.body.Len() < maxRecordedBody {
		w.body.Write(p[:min(len(p), maxRecordedBody-w.body.Len())])
	}
	return w.ResponseWriter.Write(p)
}

// Flush mantiene el streaming de las exportaciones CSV.
func (w *statusRecorder) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap permite a http.ResponseController llegar al writer original.
func (w *statusRecorder) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
