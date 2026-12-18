package db

import "testing"

func TestExtractCarpeta(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	longBox := "CAJA_MUY_LARGA_1234567890_1234567890_1234567890_EXTRA_TEXT"

	tests := []struct {
		name string
		path string
		want *string
	}{
		{"windows_forward", "C:/DIGPYSSKPGN01/PGNDDHH/I2318/00000005.PDF", strPtr("I2318")},
		{"windows_backslash", `C:\DIGPYSSKPGN01\PGNDDHH\I1930\68070.pdf`, strPtr("I1930")},
		{"zip_nested", "C:/DIGPYSSKPGN01/PGNDDHH/I2318/lote.zip/00000005.pdf", strPtr("I2318")},
		{"zip_only_parent", "I2318.zip/00000005.pdf", strPtr("I2318")},
		{"relative_dir", "I1952/205759.pdf", strPtr("I1952")},
		{"bare_filename", "00000005.pdf", nil},
		{"drive_root", "C:/00000005.pdf", nil},
		{"unix_root", "/00000005.pdf", nil},
		{"empty", "   ", nil},
		{"truncate_50", "C:/root/" + longBox + "/doc.pdf", strPtr(longBox[:50])},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ExtractCarpeta(tc.path)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("ExtractCarpeta(%q) = %q, want nil", tc.path, *got)
				}
				return
			}
			if got == nil || *got != *tc.want {
				var gotVal string
				if got != nil {
					gotVal = *got
				}
				t.Fatalf("ExtractCarpeta(%q) = %q, want %q", tc.path, gotVal, *tc.want)
			}
		})
	}
}

func TestLoadMigrationsSequence(t *testing.T) {
	pg, err := loadMigrations("postgres")
	if err != nil {
		t.Fatalf("loadMigrations(postgres): %v", err)
	}
	if len(pg) != 13 {
		t.Fatalf("postgres migrations = %d, want 13", len(pg))
	}

	ms, err := loadMigrations("sqlserver")
	if err != nil {
		t.Fatalf("loadMigrations(sqlserver): %v", err)
	}
	if len(ms) != 14 {
		t.Fatalf("sqlserver migrations = %d, want 14", len(ms))
	}
}
