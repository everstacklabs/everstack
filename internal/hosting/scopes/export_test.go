package scopes

// SetSeriesRowLimit lowers the series row cap for one test.
func SetSeriesRowLimit(n int) (restore func()) {
	old := seriesRowLimit
	seriesRowLimit = n
	return func() { seriesRowLimit = old }
}
