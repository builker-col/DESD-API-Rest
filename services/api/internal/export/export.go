package export

import (
	"bufio"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"desd-api/internal/db"
)

type ResultStore interface {
	DetectExportKind(ctx context.Context, taskID string) (string, error)
	ForEachResultPage(ctx context.Context, taskID string, visit func(db.ResultPageExport) error) error
	ForEachResultDuplicate(ctx context.Context, taskID string, visit func(db.ResultDuplicateExport) error) error
}

var nonTechnicalOrder = []string{
	"task_id",
	"nombre_archivo",
	"pagina",
	"nombre_clase",
	"confianza",
	"file_path",
}

var workerNormalOrder = []string{
	"task_id",
	"nombre_archivo",
	"pagina",
	"confianza",
	"nombre_clase",
	"modelo",
	"tiempo_inferencia",
	"file_path",
}

var duplicateOrder = []string{
	"task_id",
	"filename",
	"pagina1",
	"pagina2",
	"similitud",
	"message",
	"file_path",
}

const noDuplicatesMessage = "No se encontraron duplicados."

type pageModelPrediction struct {
	model       string
	className   string
	confidence  float64
	problematic bool
	alwaysAlert bool
}

func expandPagePredictions(p db.ResultPageExport) []pageModelPrediction {
	var out []pageModelPrediction
	if p.ConfRotacion != nil {
		cls := "no rotado"
		if p.EsRotado {
			cls = "rotado"
		}
		out = append(out, pageModelPrediction{
			model:       "rode",
			className:   cls,
			confidence:  *p.ConfRotacion,
			problematic: p.EsRotado,
		})
	}
	if p.ConfInclinacion != nil {
		cls := "no inclinado"
		if p.EsInclinado {
			cls = "inclinado"
		}
		out = append(out, pageModelPrediction{
			model:       "tilde",
			className:   cls,
			confidence:  *p.ConfInclinacion,
			problematic: p.EsInclinado,
		})
	}
	if p.ConfCorte != nil {
		cls := "sin corte de informacion"
		if p.TieneCorte {
			cls = "con corte de informacion"
		}
		out = append(out, pageModelPrediction{
			model:       "cude",
			className:   cls,
			confidence:  *p.ConfCorte,
			problematic: p.TieneCorte,
		})
	}
	if p.ConfLegibilidad != nil {
		cls := "legible"
		if p.EsIlegible {
			cls = "no legible"
		}
		out = append(out, pageModelPrediction{
			model:       "legibility",
			className:   cls,
			confidence:  *p.ConfLegibilidad,
			problematic: p.EsIlegible,
		})
	}
	if p.ConfBlanco != nil {
		cls := "con contenido"
		always := false
		if p.EsBlanco {
			cls = "en blanco"
			always = true
		} else if p.EsBlancoDudoso {
			cls = "dudosa"
			always = true
		}
		out = append(out, pageModelPrediction{
			model:       "blanco",
			className:   cls,
			confidence:  *p.ConfBlanco,
			alwaysAlert: always,
		})
	}
	return out
}

func confidenceToLabel(p float64) string {
	if p >= 95.0 {
		return "muy probable"
	}
	if p >= 90.0 {
		return "probable"
	}
	return "quizás con error"
}

func formatConfidencePct(p float64) string {
	return fmt.Sprintf("%.2f%%", p)
}

func formatOptionalFloat(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

func ResolveFieldnames(ctx context.Context, store ResultStore, taskID, formato string) ([]string, bool, error) {
	kind, err := store.DetectExportKind(ctx, taskID)
	if err != nil || kind == "" {
		return nil, false, err
	}
	if kind == db.ExportKindDuplicate {
		return duplicateOrder, true, nil
	}
	if formato == "no_tecnico" {
		return nonTechnicalOrder, true, nil
	}
	return workerNormalOrder, true, nil
}

func StreamCSV(ctx context.Context, store ResultStore, w io.Writer, taskID, formato string, fieldnames []string) error {
	bw := bufio.NewWriterSize(w, 64*1024)
	cw := csv.NewWriter(bw)

	if err := cw.Write(fieldnames); err != nil {
		return err
	}

	isDuplicate := len(fieldnames) > 1 && fieldnames[1] == "filename"
	var err error
	if isDuplicate {
		err = store.ForEachResultDuplicate(ctx, taskID, func(d db.ResultDuplicateExport) error {
			p1, p2, sim, msg := "", "", "", noDuplicatesMessage
			if d.Pagina1 != nil && d.Pagina2 != nil {
				p1 = strconv.Itoa(*d.Pagina1)
				p2 = strconv.Itoa(*d.Pagina2)
				sim = formatOptionalFloat(d.Similitud)
				msg = ""
			}
			return cw.Write([]string{
				spreadsheetText(d.TaskID),
				spreadsheetText(d.Filename),
				p1,
				p2,
				sim,
				msg,
				spreadsheetText(d.FilePath),
			})
		})
	} else {
		err = store.ForEachResultPage(ctx, taskID, func(page db.ResultPageExport) error {
			preds := expandPagePredictions(page)
			pageStr := strconv.Itoa(page.Pagina)
			tiempoStr := formatOptionalFloat(page.TiempoInferencia)
			safeTask := spreadsheetText(page.TaskID)
			safeFile := spreadsheetText(page.Filename)
			safePath := spreadsheetText(page.FilePath)

			for _, pred := range preds {
				if formato == "no_tecnico" {
					if !pred.alwaysAlert && (!pred.problematic || pred.confidence < 80.0) {
						continue
					}
					if writeErr := cw.Write([]string{
						safeTask,
						safeFile,
						pageStr,
						pred.className,
						confidenceToLabel(pred.confidence),
						safePath,
					}); writeErr != nil {
						return writeErr
					}
					continue
				}
				if writeErr := cw.Write([]string{
					safeTask,
					safeFile,
					pageStr,
					formatConfidencePct(pred.confidence),
					pred.className,
					pred.model,
					tiempoStr,
					safePath,
				}); writeErr != nil {
					return writeErr
				}
			}
			return nil
		})
	}
	if err != nil {
		return err
	}

	cw.Flush()
	if err := cw.Error(); err != nil {
		return err
	}
	return bw.Flush()
}

func ToFile(ctx context.Context, store ResultStore, taskID, formato, destPath string) (bool, error) {
	fieldnames, ok, err := ResolveFieldnames(ctx, store, taskID, formato)
	if err != nil || !ok {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o777); err != nil {
		return false, err
	}

	tmpPath := destPath + ".tmp"
	f, err := os.Create(tmpPath)
	if err != nil {
		return false, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := StreamCSV(ctx, store, f, taskID, formato, fieldnames); err != nil {
		_ = f.Close()
		return false, err
	}
	if err := f.Close(); err != nil {
		return false, err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return false, err
	}
	cleanup = false
	return true, nil
}
