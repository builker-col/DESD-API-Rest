package ingest

import (
	"reflect"
	"testing"
)

func TestDrawSample(t *testing.T) {
	counts := []pageCount{{"1", 40}, {"2_1", 1}, {"2_2", 23}}
	for percent, want := range map[int]int{1: 1, 20: 13, 50: 32, 99: 64, 100: 64} {
		s := drawSample(counts, percent, 7)
		got := 0
		for _, c := range counts {
			for page := range s.docs[c.key].selected {
				if page < 1 || page > c.pages {
					t.Fatalf("%d%%: página %d fuera del documento %s", percent, page, c.key)
				}
				got++
			}
		}
		if s.TotalPages != 64 || s.SampledPages != want || got != want {
			t.Fatalf("%d%%: total=%d sorteadas=%d repartidas=%d, want %d", percent, s.TotalPages, s.SampledPages, got, want)
		}
	}
	if !reflect.DeepEqual(drawSample(counts, 20, 7).docs, drawSample(counts, 20, 7).docs) {
		t.Fatal("la misma semilla debe repetir el sorteo")
	}
	if reflect.DeepEqual(drawSample(counts, 20, 7).docs, drawSample(counts, 20, 8).docs) {
		t.Fatal("semillas distintas deberían sortear páginas distintas")
	}
	if s := drawSample(nil, 20, 1); s.SampledPages != 0 {
		t.Fatalf("lote vacío: %d", s.SampledPages)
	}
}
