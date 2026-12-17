package settings

import "testing"

func TestSize(t *testing.T) {
	tests := []struct {
		units Units
		n     int64
		want  string
	}{
		{Binary, 0, "0 B"},
		{Binary, 1023, "1023 B"},
		{Binary, 1024, "1.0 KiB"},
		{Binary, 1536, "1.5 KiB"},
		{Binary, 348 << 20, "348 MiB"},
		{Binary, 4_000_000_000, "3.7 GiB"},
		{Decimal, 4_000_000_000, "4.0 GB"},
		{Decimal, 999, "999 B"},
		{Decimal, 123_456_789, "123 MB"},
		{"", 2048, "2.0 KiB"}, // an unset choice counts in powers of 1024
		{Binary, 1 << 60, "1048576 TiB"},
	}
	for _, tt := range tests {
		if got := tt.units.Size(tt.n); got != tt.want {
			t.Errorf("%q.Size(%d) = %q, want %q", tt.units, tt.n, got, tt.want)
		}
	}
}

func TestRate(t *testing.T) {
	if got, want := Binary.Rate(18.4*(1<<20)), "18.4 MiB/s"; got != want {
		t.Errorf("Rate = %q, want %q", got, want)
	}
}
