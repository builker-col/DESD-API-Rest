package converter

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type FileMetadata struct {
	Format      *string
	DPIX, DPIY  *float64
	HasOCR      *bool
	Compression *string
}

type resolution struct{ x, y float64 }

func InspectFileMetadata(ctx context.Context, path string) FileMetadata {
	path, err := filepath.Abs(path)
	if err != nil {
		return FileMetadata{}
	}
	format := originalFormat(path)
	if format == "" {
		return FileMetadata{}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	metadata := FileMetadata{Format: &format}
	if format == "pdf" {
		inspectPDFMetadata(ctx, path, &metadata)
	} else {
		inspectRasterMetadata(ctx, path, &metadata)
	}
	return metadata
}

func originalFormat(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()

	var header [1024]byte
	n, _ := io.ReadFull(file, header[:])
	data := header[:n]
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "png"
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return "jpeg"
	case bytes.HasPrefix(data, []byte("II*\x00")), bytes.HasPrefix(data, []byte("MM\x00*")),
		bytes.HasPrefix(data, []byte("II+\x00")), bytes.HasPrefix(data, []byte("MM\x00+")):
		return "tiff"
	case bytes.Contains(data, []byte("%PDF-")):
		return "pdf"
	default:
		return ""
	}
}

type imageTags map[string]json.RawMessage

func (tags imageTags) number(key string) float64 {
	var value float64
	_ = json.Unmarshal(tags[key], &value)
	return value
}

func inspectRasterMetadata(ctx context.Context, path string, metadata *FileMetadata) {
	hasOCR := false
	metadata.HasOCR = &hasOCR
	var compression string
	switch *metadata.Format {
	case "png":
		compression = "deflate"
	case "jpeg":
		compression = "jpeg"
	}
	if compression != "" {
		metadata.Compression = &compression
	}

	out, err := exec.CommandContext(ctx, "exiftool", "-j", "-n", "-G1",
		"-ImageWidth", "-Compression", "-XResolution", "-YResolution", "-ResolutionUnit",
		"-PixelsPerUnitX", "-PixelsPerUnitY", "-PixelUnits", path).Output()
	if err != nil {
		return
	}
	var files []imageTags
	if json.Unmarshal(out, &files) != nil || len(files) != 1 {
		return
	}
	tags := files[0]
	switch *metadata.Format {
	case "png":
		if tags.number("PNG-pHYs:PixelUnits") == 1 {
			metadata.setResolution(scaledResolution(
				tags.number("PNG-pHYs:PixelsPerUnitX"), tags.number("PNG-pHYs:PixelsPerUnitY"), 0.0254,
			))
		}
	case "jpeg":
		dpi := tags.resolution("IFD0", 2, 3)
		if dpi == (resolution{}) {
			dpi = tags.resolution("JFIF", 1, 2)
		}
		metadata.setResolution(dpi)
	case "tiff":
		var readings imageReadings
		for key := range tags {
			group, ok := strings.CutSuffix(key, ":ImageWidth")
			if !ok || !strings.HasPrefix(group, "IFD") {
				continue
			}
			if _, err := strconv.Atoi(strings.TrimPrefix(group, "IFD")); err != nil {
				continue
			}
			code := int(tags.number(group + ":Compression"))
			if _, present := tags[group+":Compression"]; !present {
				code = 1 // TIFF default for an omitted Compression tag.
			}
			readings.add(tags.resolution(group, 2, 3), tiffCompression[code])
		}
		readings.apply(metadata)
	}
}

func (tags imageTags) resolution(group string, inch, cm float64) resolution {
	x, y := tags.number(group+":XResolution"), tags.number(group+":YResolution")
	switch tags.number(group + ":ResolutionUnit") {
	case inch:
		return scaledResolution(x, y, 1)
	case cm:
		return scaledResolution(x, y, 2.54)
	default:
		return resolution{}
	}
}

func scaledResolution(x, y, scale float64) resolution {
	x, y = math.Round(x*scale*100)/100, math.Round(y*scale*100)/100
	if x <= 0 || y <= 0 || math.IsInf(x, 0) || math.IsInf(y, 0) || math.IsNaN(x) || math.IsNaN(y) {
		return resolution{}
	}
	return resolution{x, y}
}

func (m *FileMetadata) setResolution(value resolution) {
	if value != (resolution{}) {
		m.DPIX, m.DPIY = &value.x, &value.y
	}
}

type imageReadings struct {
	count              int
	dpi                resolution
	differentDPI       bool
	compression        string
	mixedCompression   bool
	unknownCompression bool
}

func (r *imageReadings) add(dpi resolution, compression string) {
	if r.count == 0 {
		r.dpi = dpi
	} else if dpi != r.dpi {
		r.differentDPI = true
	}
	r.count++
	if compression == "" {
		r.unknownCompression = true
	} else if r.compression == "" {
		r.compression = compression
	} else if compression != r.compression {
		r.mixedCompression = true
	}
}

func (r imageReadings) apply(m *FileMetadata) {
	if !r.differentDPI {
		m.setResolution(r.dpi)
	}
	switch {
	case r.mixedCompression:
		mixed := "mixed"
		m.Compression = &mixed
	case r.compression != "" && !r.unknownCompression:
		m.Compression = &r.compression
	}
}

var tiffCompression = map[int]string{
	1: "none", 2: "ccitt-1d", 3: "ccitt-g3", 4: "ccitt-g4", 5: "lzw",
	6: "jpeg", 7: "jpeg", 8: "deflate", 32773: "packbits", 32946: "deflate",
	34661: "jbig", 34712: "jpeg2000", 50000: "zstd", 50001: "webp",
}
