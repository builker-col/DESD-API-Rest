// Package janitor borra restos antiguos del volumen compartido, que en disco sobreviven a reinicios.
package janitor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxAge   = 24 * time.Hour
	interval = time.Hour
)

// StatusFunc devuelve el estado de una tarea, o "" si no existe o fue eliminada.
type StatusFunc func(ctx context.Context, taskID string) (string, error)

// Run limpia dir al arrancar y luego cada hora.
func Run(ctx context.Context, dir string, status StatusFunc) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		Sweep(ctx, dir, status, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Sweep borra carpetas temporales y de tareas terminadas sin cambios en las últimas 24 h.
// Las tareas en curso no se tocan, aunque lleven mucho tiempo en cola.
func Sweep(ctx context.Context, dir string, status StatusFunc, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || name == "lost+found" {
			continue
		}
		info, err := e.Info()
		if err != nil || now.Sub(info.ModTime()) < maxAge {
			continue
		}
		if !strings.HasPrefix(name, "__upload_") && !strings.HasPrefix(name, "__zip_") {
			state, err := status(ctx, name)
			if err != nil || (state != "" && state != "COMPLETED" && state != "FAILED") {
				continue
			}
		}
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			fmt.Printf("[janitor] No se pudo borrar %s: %v\n", name, err)
			continue
		}
		fmt.Printf("[janitor] Borrado resto antiguo: %s\n", name)
	}
}
