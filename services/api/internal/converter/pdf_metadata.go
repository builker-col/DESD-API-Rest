package converter

import (
	"bufio"
	"context"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

type embeddedImage struct {
	page        int
	dpi         resolution
	compression string
	objectID    string
}

func inspectPDFMetadata(ctx context.Context, path string, metadata *FileMetadata) {
	out, err := exec.CommandContext(ctx, "pdfimages", "-list", path).Output()
	if err != nil {
		return
	}
	var images []embeddedImage
	rasterPages := make(map[int]bool)
	var objects []string
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 15 || fields[2] != "image" {
			continue
		}
		page, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		x, _ := strconv.ParseFloat(fields[len(fields)-4], 64)
		y, _ := strconv.ParseFloat(fields[len(fields)-3], 64)
		image := embeddedImage{
			page: page, dpi: scaledResolution(x, y, 1),
			compression: pdfImageEncodings[fields[8]],
		}
		if image.compression == "" && fields[8] == "image" {
			if id, err := strconv.Atoi(fields[10]); err == nil && id > 0 {
				image.objectID = fields[10]
				objects = append(objects, image.objectID)
			}
		}
		images = append(images, image)
		rasterPages[image.page] = true
	}

	metadata.HasOCR = pdfOCR(ctx, path, rasterPages)
	filters := pdfImageFilters(ctx, path, objects)
	var readings imageReadings
	for _, image := range images {
		compression := image.compression
		if compression == "" {
			compression = filters[image.objectID]
		}
		readings.add(image.dpi, compression)
	}
	readings.apply(metadata)
}

var pdfImageEncodings = map[string]string{
	"jpeg": "jpeg", "jp2": "jpeg2000", "jpx": "jpeg2000", "jbig2": "jbig2", "ccitt": "ccitt",
}

var pdfFilterNames = map[string]string{
	"FlateDecode": "deflate", "LZWDecode": "lzw", "RunLengthDecode": "run-length",
	"DCTDecode": "jpeg", "JPXDecode": "jpeg2000", "JBIG2Decode": "jbig2", "CCITTFaxDecode": "ccitt",
}

var pdfFilter = regexp.MustCompile(`/Filter\s*(\[[^\]]*\]|/[[:alnum:]]+)`)

func pdfImageFilters(ctx context.Context, path string, objects []string) map[string]string {
	result := make(map[string]string)
	seen := make(map[string]bool)
	ids := make([]string, 0, len(objects))
	for _, id := range objects {
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	for len(ids) > 0 && ctx.Err() == nil {
		n := min(len(ids), 128)
		out, err := exec.CommandContext(ctx, "mutool", append([]string{"show", "-g", path}, ids[:n]...)...).Output()
		ids = ids[n:]
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(out), "\n") {
			id, _, ok := strings.Cut(line, " ")
			if !ok || !seen[id] || !strings.HasSuffix(line, " stream") {
				continue
			}
			match := pdfFilter.FindStringSubmatch(line)
			if match == nil && !strings.Contains(line, "/Filter") {
				result[id] = "none"
				continue
			}
			if match != nil {
				for _, name := range strings.FieldsFunc(match[1], func(r rune) bool {
					return r == '/' || r == '[' || r == ']' || r == ' '
				}) {
					if compression, ok := pdfFilterNames[name]; ok {
						result[id] = compression
					}
				}
			}
		}
	}
	return result
}

func pdfOCR(ctx context.Context, path string, rasterPages map[int]bool) *bool {
	found := false
	if len(rasterPages) == 0 {
		return &found
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "mutool", "draw", "-F", "trace", path)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil
	}
	if err := cmd.Start(); err != nil {
		return nil
	}

	page := 0
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "<page ") {
			page++
		}
		if rasterPages[page] && strings.HasPrefix(line, "<ignore_text ") {
			cancel()
			_ = cmd.Wait()
			found = true
			return &found
		}
	}
	scanErr := scanner.Err()
	if scanErr != nil {
		cancel()
	}
	if err := cmd.Wait(); err != nil || scanErr != nil || page == 0 {
		return nil
	}
	return &found
}
