package projects

import (
	"encoding/json"
	"math"
	"time"
)

// The first 135 bins resolve tenths of a millisecond up to 1 ms, then
// whole milliseconds up to 125 ms. Eight bins per doubling above that
// keep rounding within 4.5% until saturation (over an hour).
type responseBins [256]int64

func responseBin(d time.Duration) int {
	ms := float64(d) / float64(time.Millisecond)
	switch {
	case ms < 1:
		return int(math.Round(ms * 10))
	case ms <= 125:
		return 9 + int(math.Round(ms))
	default:
		return min(255, 134+int(math.Round(8*math.Log2(ms/125))))
	}
}

func responseMS(i int) float64 {
	switch {
	case i < 10:
		return float64(i) / 10
	case i <= 134:
		return float64(i - 9)
	default:
		return 125 * math.Exp2(float64(i-134)/8)
	}
}

// Store only occupied bins. The public request path never allocates a map
// or a slice for each individual observation.
func (b *responseBins) MarshalJSON() ([]byte, error) {
	sparse := map[uint8]int64{}
	for i, count := range b {
		if count > 0 {
			sparse[uint8(i)] = count
		}
	}
	return json.Marshal(sparse)
}

func (b *responseBins) median(total int64) float64 {
	var count int64
	var lower float64
	for i, n := range b {
		if n == 0 {
			continue
		}
		if count <= (total-1)/2 {
			lower = responseMS(i)
		}
		count += n
		if count > total/2 {
			return (lower + responseMS(i)) / 2
		}
	}
	return 0
}
