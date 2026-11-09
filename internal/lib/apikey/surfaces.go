package apikey

// Surface is an externally reachable capability of a bot key.
type Surface string

const (
	SurfaceInference Surface = "inference"
	SurfaceMCP       Surface = "mcp"
	SurfaceTelemetry Surface = "telemetry"
	SurfaceA2A       Surface = "a2a"
)

func ValidSurface(s Surface) bool {
	switch s {
	case SurfaceInference, SurfaceMCP, SurfaceTelemetry, SurfaceA2A:
		return true
	}
	return false
}

// Allowed preserves SQL NULL (ordinary keys) versus an empty, restricted set.
func Allowed(surfaces []string, s Surface) bool {
	if surfaces == nil {
		return true
	}
	if !ValidSurface(s) {
		return false
	}
	for _, allowed := range surfaces {
		if allowed == string(s) {
			return true
		}
	}
	return false
}
