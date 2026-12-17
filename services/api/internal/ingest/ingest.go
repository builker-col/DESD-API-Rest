package ingest

import (
	"archive/zip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"desd-api/internal/config"
	"desd-api/internal/converter"
	"desd-api/internal/db"
	"desd-api/internal/diskspace"
	"desd-api/internal/queue"
)

type WorkerPageMessage struct {
	Filename  string   `json:"filename"`
	FilePath  string   `json:"file_path"`
	TaskID    string   `json:"task_id"`
	Models    []string `json:"models"`
	Page      int      `json:"page"`
	FileIndex int      `json:"file_index"`
	// ResultFileID enlaza los resultados con su fila de result_file.
	ResultFileID int `json:"result_file_id"`
}

type DuplicateTaskMessage struct {
	FolderPath string `json:"folder_path"`
	TaskID     string `json:"task_id"`
}

type StagedInput struct {
	Index             int
	Path              string
	Filename          string
	SourcePath        string
	SizeBytes         int64
	RemoveAfterIngest bool
}

// FileRegistry persiste los archivos de un lote.
type FileRegistry interface {
	InsertResultFile(ctx context.Context, resultID int, taskID string, file db.ResultFile) (int, error)
	SetResultFilePages(ctx context.Context, fileID, pages int) error
	DeleteResultFile(ctx context.Context, fileID int) error
}

// Batch identifica el lote que se está ingiriendo.
type Batch struct {
	ResultID int
	TaskID   string
	Source   string
	Files    FileRegistry
	// Sample limita el lote a las páginas sorteadas; nil procesa todas.
	Sample *Sample
}

var (
	ValidWorkerModels = map[string]bool{"rode": true, "cude": true, "tilde": true, "legibility": true, "blanco": true}
	validDocExt       = map[string]bool{"pdf": true, "tif": true, "tiff": true}
	validImgExt       = map[string]bool{"jpg": true, "jpeg": true, "png": true}
	ignoredNames      = map[string]bool{".ds_store": true, "thumbs.db": true, "desktop.ini": true, ".gitkeep": true}
	ignoredExt        = []string{".tmp", ".part", ".crdownload", ".partial"}
)

func IsIgnoredFile(name string) bool {
	lower := strings.ToLower(name)
	if ignoredNames[lower] || lower == "trigger.txt" || lower == "trigger.json" {
		return true
	}
	if strings.HasPrefix(name, "._") || strings.HasPrefix(name, ".") {
		return true
	}
	for _, suf := range ignoredExt {
		if strings.HasSuffix(lower, suf) {
			return true
		}
	}
	return false
}

func UniqueModels(raw string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, part := range strings.Split(raw, ",") {
		m := strings.ToLower(strings.TrimSpace(part))
		if m != "" && !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// Summary resume la ingesta de un lote.
type Summary struct {
	ValidFiles int
	// Pages son las páginas encoladas, incluidas las de archivos que fallaron a medias.
	Pages  int
	Failed []string
	// Incomplete indica que un archivo quedó truncado o sin procesar por falta de espacio.
	Incomplete bool
}

func FilesStreaming(
	ctx context.Context,
	cfg config.Config,
	pub *queue.Publisher,
	batch Batch,
	models []string,
	isDuplicate bool,
	inputs []StagedInput,
	onFileError func(in StagedInput, err error),
) Summary {
	cfg.Converter.BeforeRender = func(ctx context.Context) error {
		return diskspace.Wait(ctx, cfg.SharedDataDir)
	}
	taskID := batch.TaskID
	taskSharedDir := filepath.Join(cfg.SharedDataDir, taskID)
	_ = os.MkdirAll(taskSharedDir, 0o777)

	// Archivo centinela mientras dura la ingesta: impide que os.rmdir() del worker
	// borre taskSharedDir antes de que todos los archivos del lote terminen de convertirse.
	sentinelPath := filepath.Join(taskSharedDir, ".ingesting")
	_ = os.WriteFile(sentinelPath, []byte("1"), 0o666)
	defer func() {
		_ = os.Remove(sentinelPath)
		_ = os.Remove(taskSharedDir) // Solo elimina si ya quedó vacío
	}()

	jobsCh := make(chan StagedInput, len(inputs))
	for _, in := range inputs {
		jobsCh <- in
	}
	close(jobsCh)

	workers := cfg.IngestWorkers
	if len(inputs) < workers {
		workers = len(inputs)
	}
	if workers < 1 {
		workers = 1
	}

	var summary Summary
	var mu sync.Mutex
	var wg sync.WaitGroup

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for in := range jobsCh {
				vc, pages, err := ingestSingle(ctx, cfg, pub, batch, taskSharedDir, models, isDuplicate, in)
				if in.RemoveAfterIngest && in.Path != "" {
					_ = os.Remove(in.Path)
				}
				mu.Lock()
				summary.Pages += pages
				if err != nil {
					summary.Failed = append(summary.Failed, in.Filename)
					// En duplicados no hay páginas encoladas: el documento parcial se descarta.
					if (!isDuplicate && pages > 0) || diskspace.IsNoSpace(err) || diskspace.Low(cfg.SharedDataDir) {
						summary.Incomplete = true
					}
				} else {
					summary.ValidFiles += vc
				}
				mu.Unlock()
				if err != nil {
					if onFileError != nil {
						onFileError(in, err)
					} else {
						fmt.Printf("[ingest] Error en %s: %v\n", in.Filename, err)
					}
				}
			}
		}()
	}
	wg.Wait()

	return summary
}

func ingestSingle(
	ctx context.Context,
	cfg config.Config,
	pub *queue.Publisher,
	batch Batch,
	taskSharedDir string,
	models []string,
	isDuplicate bool,
	in StagedInput,
) (int, int, error) {
	lower := strings.ToLower(filepath.Base(in.Filename))
	ext := strings.TrimPrefix(filepath.Ext(lower), ".")
	basePath := strings.TrimSpace(in.SourcePath)
	if basePath == "" {
		basePath = in.Filename
	}

	if batch.Sample != nil {
		if err := batch.Sample.failed[in.Index]; err != nil {
			return 0, 0, fmt.Errorf("contando páginas de %s: %w", in.Filename, err)
		}
	}

	if ext == "zip" {
		zr, err := zip.OpenReader(in.Path)
		if err != nil {
			return 0, 0, err
		}
		defer zr.Close()

		tmpDir, err := os.MkdirTemp(cfg.SharedDataDir, "__zip_*")
		if err != nil {
			return 0, 0, err
		}
		defer os.RemoveAll(tmpDir)

		vc := 0
		pages := 0
		innerIdx := 0
		for _, zf := range supportedEntries(&zr.Reader) {
			innerName := strings.ToLower(filepath.Base(zf.Name))
			innerExt := extensionOf(innerName)
			innerIdx++

			if err := diskspace.Wait(ctx, cfg.SharedDataDir); err != nil {
				return vc, pages, err
			}
			extractedPath := filepath.Join(tmpDir, fmt.Sprintf("%d_%s", innerIdx, innerName))
			if err := extractEntry(zf, extractedPath); err != nil {
				return vc, pages, err
			}

			c, p, err := ingestDocument(ctx, cfg, pub, batch, db.ResultFile{
				Filename:  innerName,
				FilePath:  basePath + "/" + zf.Name,
				SizeBytes: int64(zf.UncompressedSize64),
			}, in.Index, fmt.Sprintf("%d_%d", in.Index, innerIdx), extractedPath, innerExt, taskSharedDir, models, isDuplicate)
			pages += p
			if err != nil {
				return vc, pages, err
			}
			_ = os.Remove(extractedPath)
			vc += c
		}
		if vc == 0 {
			return 0, 0, fmt.Errorf("ZIP sin archivos soportados: %s", in.Filename)
		}
		return vc, pages, nil
	}

	vc, pages, err := ingestDocument(ctx, cfg, pub, batch, db.ResultFile{
		Filename:  lower,
		FilePath:  basePath,
		SizeBytes: in.SizeBytes,
	}, in.Index, strconv.Itoa(in.Index), in.Path, ext, taskSharedDir, models, isDuplicate)
	if err != nil {
		return 0, pages, err
	}
	return vc, pages, nil
}

// ingestDocument registra el archivo antes de convertirlo, porque los workers
// pueden guardar resultados mientras la conversión sigue en curso.
func ingestDocument(
	ctx context.Context,
	cfg config.Config,
	pub *queue.Publisher,
	batch Batch,
	file db.ResultFile,
	fileIdx int,
	prefixID, srcPath, ext, taskSharedDir string,
	models []string,
	isDuplicate bool,
) (int, int, error) {
	if !validDocExt[ext] && !validImgExt[ext] {
		return 0, 0, fmt.Errorf("extensión no soportada: %s", file.Filename)
	}
	if isDuplicate && validImgExt[ext] {
		return 0, 0, fmt.Errorf("detección de duplicados solo soporta PDF/TIFF: %s", file.Filename)
	}

	metadata := converter.InspectFileMetadata(ctx, srcPath)
	file.Source = batch.Source
	file.FileFormat = metadata.Format
	file.DPIX = metadata.DPIX
	file.DPIY = metadata.DPIY
	file.HasOCR = metadata.HasOCR
	file.Compression = metadata.Compression
	var selected func(int) bool
	skip := false
	if batch.Sample != nil {
		doc := batch.Sample.docs[prefixID]
		if doc == nil {
			return 0, 0, fmt.Errorf("sin sorteo para %s", file.Filename)
		}
		pagesCSV := doc.csv()
		file.TotalPages, file.SampledPages = &doc.total, &pagesCSV
		selected = func(page int) bool { return doc.selected[page] }
		skip = len(doc.selected) == 0
	}
	fileID, err := batch.Files.InsertResultFile(ctx, batch.ResultID, batch.TaskID, file)
	if err != nil {
		return 0, 0, fmt.Errorf("registrando %s: %w", file.Filename, err)
	}

	// Un archivo sin páginas sorteadas queda registrado, pero no se convierte.
	if skip {
		return 1, 0, nil
	}

	vc, pages, convErr := convertAndStreamOne(ctx, cfg, pub, fileIdx, fileID, prefixID, srcPath, file.Filename, ext, batch.TaskID, taskSharedDir, models, isDuplicate, selected)

	// El registro debe quedar consistente aunque el cliente haya cancelado.
	dbCtx := context.WithoutCancel(ctx)
	if convErr != nil && pages == 0 {
		err = batch.Files.DeleteResultFile(dbCtx, fileID)
	} else {
		err = batch.Files.SetResultFilePages(dbCtx, fileID, pages)
	}
	if err != nil {
		fmt.Printf("[ingest] Error actualizando el registro de %s: %v\n", file.Filename, err)
	}
	return vc, pages, convErr
}

func convertAndStreamOne(
	ctx context.Context,
	cfg config.Config,
	pub *queue.Publisher,
	fileIdx, fileID int,
	prefixID, srcPath, lowerName, ext, taskID, taskSharedDir string,
	models []string,
	isDuplicate bool,
	selected func(page int) bool,
) (int, int, error) {
	if validDocExt[ext] {
		if isDuplicate {
			docDir := duplicateDocDir(taskSharedDir, fileID, lowerName)
			pages, err := converter.ConvertDocumentStreaming(ctx, cfg.Converter, srcPath, lowerName, docDir, "page", nil)
			if err != nil {
				_ = os.RemoveAll(filepath.Dir(docDir)) // un documento a medias no debe compararse
				return 0, 0, err
			}
			return 1, pages, nil
		}

		// published cuenta lo que ya está en la cola, aunque la conversión falle después.
		var mu sync.Mutex
		published := make(map[string]bool)
		onPage := func(pageNum int, imgPath string) error {
			if selected != nil && !selected(pageNum) {
				return os.Remove(imgPath)
			}
			err := pub.PublishJSON(ctx, cfg.WorkerQueue, WorkerPageMessage{
				Filename:     lowerName,
				FilePath:     imgPath,
				TaskID:       taskID,
				Models:       models,
				Page:         pageNum,
				FileIndex:    fileIdx,
				ResultFileID: fileID,
			})
			if err == nil {
				mu.Lock()
				published[imgPath] = true
				mu.Unlock()
			}
			return err
		}
		baseNoExt := strings.TrimSuffix(lowerName, filepath.Ext(lowerName))
		pagePrefix := fmt.Sprintf("%s_%s_page", prefixID, baseNoExt)
		pages, err := converter.ConvertDocumentStreaming(
			ctx,
			cfg.Converter,
			srcPath,
			lowerName,
			taskSharedDir,
			pagePrefix,
			onPage,
		)
		if err != nil {
			removeUnpublished(taskSharedDir, pagePrefix, published)
			return 0, len(published), err
		}
		if selected != nil {
			pages = len(published)
		}
		return 1, pages, nil
	}

	if validImgExt[ext] {
		if isDuplicate {
			return 0, 0, fmt.Errorf("detección de duplicados solo soporta PDF/TIFF: %s", lowerName)
		}
		dst := filepath.Join(taskSharedDir, fmt.Sprintf("%s_%s.jpg", prefixID, strings.TrimSuffix(lowerName, filepath.Ext(lowerName))))
		if err := converter.OptimizeImageToDir(ctx, cfg.Converter, srcPath, dst); err != nil {
			return 0, 0, err
		}
		if err := pub.PublishJSON(ctx, cfg.WorkerQueue, WorkerPageMessage{
			Filename:     lowerName,
			FilePath:     dst,
			TaskID:       taskID,
			Models:       models,
			Page:         1,
			FileIndex:    fileIdx,
			ResultFileID: fileID,
		}); err != nil {
			_ = os.Remove(dst)
			return 0, 0, err
		}
		return 1, 1, nil
	}

	return 0, 0, fmt.Errorf("extensión no soportada: %s", lowerName)
}

// removeUnpublished borra las imágenes de un documento fallido que ningún worker va a consumir.
func removeUnpublished(dir, pagePrefix string, published map[string]bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		for _, tmp := range []string{"__fast_", "__m_", "__p_", "__s_"} {
			name = strings.TrimPrefix(name, tmp)
		}
		path := filepath.Join(dir, e.Name())
		if strings.HasPrefix(name, pagePrefix) && !published[path] {
			_ = os.Remove(path)
		}
	}
}

// duplicateDocDir separa por id los documentos de un lote que comparten nombre.
// El servicio duplicate lee esta estructura en services/documents.py.
func duplicateDocDir(taskDir string, fileID int, name string) string {
	return filepath.Join(taskDir, strconv.Itoa(fileID), name)
}
