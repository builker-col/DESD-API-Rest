// Package diskspace frena la conversión cuando el volumen compartido se está llenando.
package diskspace

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"time"
)

const (
	maxReserve = 2 << 30 // nunca se reservan más de 2 GB
	// Debe quedar por debajo del WriteTimeout del servidor HTTP (10 min).
	waitTimeout  = 5 * time.Minute
	pollInterval = 500 * time.Millisecond
)

// reserve es el espacio libre mínimo para un volumen de total bytes: el 10 %, con tope.
func reserve(total uint64) uint64 {
	return min(total/10, maxReserve)
}

// Low indica si el volumen de dir está por debajo de la reserva.
func Low(dir string) bool {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return false
	}
	size := uint64(st.Bsize)
	return uint64(st.Bavail)*size < reserve(uint64(st.Blocks)*size)
}

// Wait bloquea hasta que dir tenga espacio libre. Los workers lo liberan al procesar.
// Si se agota el tiempo devuelve un error que envuelve syscall.ENOSPC.
func Wait(ctx context.Context, dir string) error {
	return wait(ctx, func() bool { return Low(dir) }, waitTimeout, pollInterval)
}

func wait(ctx context.Context, low func() bool, timeout, interval time.Duration) error {
	deadline := time.Now().Add(timeout)
	for low() {
		if time.Now().After(deadline) {
			return fmt.Errorf("sin espacio en el volumen compartido tras %s: %w", timeout, syscall.ENOSPC)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
	return nil
}

// IsNoSpace reconoce el error del sistema y el texto de las herramientas externas.
func IsNoSpace(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ENOSPC) {
		return true
	}
	msg := strings.ToLower(err.Error())
	// "out of disk space" es el texto de pdftoppm.
	return strings.Contains(msg, "no space left on device") || strings.Contains(msg, "out of disk space")
}
