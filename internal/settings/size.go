package settings

import (
	"math"
	"strconv"
)

var (
	binaryNames  = [...]string{"B", "KiB", "MiB", "GiB", "TiB"}
	decimalNames = [...]string{"B", "KB", "MB", "GB", "TB"}
)

// Size writes n bytes in u: 18.4 MiB, or 19.3 MB.
func (u Units) Size(n int64) string { return u.format(float64(n)) }

// Rate writes a transfer rate in u: 18.4 MiB/s.
func (u Units) Rate(bytesPerSecond float64) string { return u.format(bytesPerSecond) + "/s" }

func (u Units) format(v float64) string {
	step, names := 1024.0, binaryNames
	if u == Decimal {
		step, names = 1000, decimalNames
	}
	i := 0
	for math.Abs(v) >= step && i < len(names)-1 {
		v /= step
		i++
	}
	digits := 1
	if i == 0 || math.Abs(v) >= 100 {
		digits = 0
	}
	return strconv.FormatFloat(v, 'f', digits, 64) + " " + names[i]
}
