package ingest

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"desd-api/internal/config"
	"desd-api/internal/converter"
	"desd-api/internal/diskspace"
)

// Sample es el sorteo de páginas de un lote que solo se procesa en parte.
type Sample struct {
	Percent int
	Seed    int64
	// TotalPages son las páginas del lote; SampledPages, las sorteadas.
	TotalPages   int
	SampledPages int

	docs map[string]*docSample
	// failed guarda, por índice de entrada, los archivos cuyas páginas no se pudieron contar.
	failed map[int]error
}

type docSample struct {
	total    int
	selected map[int]bool
}

// csv devuelve las páginas sorteadas en orden, separadas por ';'.
func (d *docSample) csv() string {
	pages := make([]int, 0, len(d.selected))
	for p := range d.selected {
		pages = append(pages, p)
	}
	sort.Ints(pages)
	parts := make([]string, len(pages))
	for i, p := range pages {
		parts[i] = strconv.Itoa(p)
	}
	return strings.Join(parts, ";")
}

type pageCount struct {
	key   string
	pages int
}

// PlanSample cuenta las páginas de todo el lote y sortea el porcentaje pedido,
// redondeado hacia arriba.
func PlanSample(ctx context.Context, cfg config.Config, inputs []StagedInput, percent int, seed int64) *Sample {
	var counts []pageCount
	failed := make(map[int]error)
	for _, in := range inputs {
		found, err := countInput(ctx, cfg, in)
		if err != nil {
			failed[in.Index] = err
			continue
		}
		counts = append(counts, found...)
	}
	s := drawSample(counts, percent, seed)
	s.failed = failed
	return s
}

// drawSample elige las páginas al azar sobre el total del lote.
func drawSample(counts []pageCount, percent int, seed int64) *Sample {
	s := &Sample{Percent: percent, Seed: seed, docs: make(map[string]*docSample, len(counts))}
	for _, c := range counts {
		s.TotalPages += c.pages
		s.docs[c.key] = &docSample{total: c.pages, selected: make(map[int]bool)}
	}
	s.SampledPages = (s.TotalPages*percent + 99) / 100

	rng := rand.New(rand.NewPCG(uint64(seed), 0))
	chosen := rng.Perm(s.TotalPages)[:s.SampledPages]
	sort.Ints(chosen)
	next, offset := 0, 0
	for _, c := range counts {
		for ; next < len(chosen) && chosen[next] < offset+c.pages; next++ {
			s.docs[c.key].selected[chosen[next]-offset+1] = true
		}
		offset += c.pages
	}
	return s
}

// countInput usa las mismas claves que ingestSingle: "3" o, dentro de un ZIP, "3_1".
func countInput(ctx context.Context, cfg config.Config, in StagedInput) ([]pageCount, error) {
	ext := extensionOf(in.Filename)
	if ext != "zip" {
		if !validDocExt[ext] && !validImgExt[ext] {
			return nil, nil // ingestDocument informa la extensión no soportada
		}
		pages, err := converter.CountPages(ctx, in.Path, ext)
		if err != nil {
			return nil, err
		}
		return []pageCount{{key: strconv.Itoa(in.Index), pages: pages}}, nil
	}

	zr, err := zip.OpenReader(in.Path)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	tmpDir, err := os.MkdirTemp(cfg.SharedDataDir, "__zip_*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	var out []pageCount
	for i, zf := range supportedEntries(&zr.Reader) {
		name := strings.ToLower(filepath.Base(zf.Name))
		innerExt := extensionOf(name)
		pages := 1
		if validDocExt[innerExt] {
			if err := diskspace.Wait(ctx, cfg.SharedDataDir); err != nil {
				return nil, err
			}
			path := filepath.Join(tmpDir, fmt.Sprintf("%d_%s", i+1, name))
			if err := extractEntry(zf, path); err != nil {
				return nil, err
			}
			pages, err = converter.CountPages(ctx, path, innerExt)
			_ = os.Remove(path)
			if err != nil {
				return nil, err
			}
		}
		out = append(out, pageCount{key: fmt.Sprintf("%d_%d", in.Index, i+1), pages: pages})
	}
	return out, nil
}

func extensionOf(name string) string {
	return strings.TrimPrefix(filepath.Ext(strings.ToLower(filepath.Base(name))), ".")
}

// supportedEntries son los archivos de un ZIP que se procesan, en su orden.
func supportedEntries(zr *zip.Reader) []*zip.File {
	var out []*zip.File
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() || IsIgnoredFile(filepath.Base(zf.Name)) {
			continue
		}
		if ext := extensionOf(zf.Name); validDocExt[ext] || validImgExt[ext] {
			out = append(out, zf)
		}
	}
	return out
}

func extractEntry(zf *zip.File, path string) error {
	rc, err := zf.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, rc); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
