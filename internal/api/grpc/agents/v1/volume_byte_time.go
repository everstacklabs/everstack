package v1

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"math"
	"math/big"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/storage"
)

// Hourly listings are not a change log. For each key we can observe its
// opening size, closing size and the last write time. A disappeared object
// has no deletion time. Model one change, use its timestamp where possible
// and the midpoint otherwise. The bounds cover variations in the unknown
// change times only. Objects created and removed between polls are invisible.
type volumeSample struct {
	Sizes       map[string]int64
	UsedBytes   int64
	GiBHours    float64
	MinGiBHours float64
	MaxGiBHours float64
	Unobserved  int
}

// Store no filenames. Include the volume id so the same path in two
// volumes does not have the same identifier.
func objectFingerprint(volumeID, key string) string {
	digest := sha256.Sum256([]byte(volumeID + "\x00" + key))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// Accumulate integer byte-microseconds before one conversion. Even 1 GiB
// over a working day would overflow int64.
type byteTime struct{ total big.Int }

func (b *byteTime) add(size, micros int64) {
	var term, span big.Int
	term.SetInt64(size)
	term.Mul(&term, span.SetInt64(micros))
	b.total.Add(&b.total, &term)
}

func (b *byteTime) gibHours() float64 {
	denom := new(big.Int).Mul(big.NewInt(1<<30), big.NewInt(time.Hour.Microseconds()))
	n, _ := new(big.Rat).SetFrac(&b.total, denom).Float64()
	return n
}

func sampleVolume(v *Volume, start, end time.Time, opening map[string]int64, objects []storage.BucketObject) (volumeSample, error) {
	var fixed, low, high byteTime
	elapsed := end.UnixMicro() - start.UnixMicro()
	if elapsed <= 0 || v.UsedBytes < 0 {
		return volumeSample{}, errors.New("invalid volume measurement window")
	}
	s := volumeSample{Sizes: make(map[string]int64, len(objects))}
	unknown := func(before, after int64) {
		if before != after {
			s.Unobserved++
		}
		low.add(min(before, after), elapsed)
		high.add(max(before, after), elapsed)
	}
	// An older deployment persisted only the aggregate byte count. Match
	// unchanged bytes first, then interpolate the remainder once.
	legacyBytes := v.UsedBytes
	prefix := volumeObjectPrefix(v.ID)
	for _, obj := range objects {
		if !strings.HasPrefix(obj.Key, prefix) || obj.SizeBytes < 0 || obj.SizeBytes > math.MaxInt64-s.UsedBytes {
			return volumeSample{}, errors.New("out-of-scope or invalid volume object")
		}
		id := objectFingerprint(v.ID, obj.Key)
		if _, ok := s.Sizes[id]; ok {
			return volumeSample{}, errors.New("duplicate object in volume listing")
		}
		s.Sizes[id] = obj.SizeBytes
		s.UsedBytes += obj.SizeBytes
		before := opening[id]
		if opening == nil && v.UsageMeasuredAt.Valid && !obj.LastModified.After(start) {
			before = min(legacyBytes, obj.SizeBytes)
			legacyBytes -= before
		}
		switch {
		case obj.LastModified.IsZero():
			unknown(before, obj.SizeBytes)
		case !obj.LastModified.After(start) && (opening == nil || before == obj.SizeBytes):
			// Already present at the start, including the first sweep.
			fixed.add(obj.SizeBytes, elapsed)
		case obj.LastModified.Before(start):
			// The closing object conflicts with the opening sample.
			unknown(before, obj.SizeBytes)
		default:
			// A multi-page listing can see an update past the chosen end.
			// Never assign it a negative duration.
			untilChange := min(obj.LastModified.UnixMicro()-start.UnixMicro(), elapsed)
			fixed.add(before, untilChange)
			fixed.add(obj.SizeBytes, elapsed-untilChange)
		}
	}
	if opening == nil {
		if v.UsageMeasuredAt.Valid && legacyBytes > 0 {
			unknown(legacyBytes, 0)
		}
	} else {
		var previous int64
		for id, size := range opening {
			if size < 0 || size > math.MaxInt64-previous {
				return volumeSample{}, errors.New("invalid opening volume sample")
			}
			previous += size
			if _, ok := s.Sizes[id]; !ok {
				unknown(size, 0)
			}
		}
		if previous != v.UsedBytes {
			return volumeSample{}, errors.New("opening inventory disagrees with measured volume size")
		}
	}
	known := fixed.gibHours()
	s.MinGiBHours = known + low.gibHours()
	s.MaxGiBHours = known + high.gibHours()
	s.GiBHours = (s.MinGiBHours + s.MaxGiBHours) / 2
	return s, nil
}
