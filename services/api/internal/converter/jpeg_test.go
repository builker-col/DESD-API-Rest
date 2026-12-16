package converter

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCompleteJPEG(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]struct {
		data []byte
		want bool
	}{
		"completo": {[]byte{0xFF, 0xD8, 1, 2, 0xFF, 0xD9}, true},
		"relleno":  {[]byte{0xFF, 0xD8, 1, 0xFF, 0xD9, 0, 0}, true},
		"truncado": {[]byte{0xFF, 0xD8, 1, 2, 3, 4}, false},
		"vacio":    {nil, false},
	}
	for name, c := range cases {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, c.data, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := completeJPEG(path); got != c.want {
			t.Errorf("%s: %v, esperado %v", name, got, c.want)
		}
	}
}
