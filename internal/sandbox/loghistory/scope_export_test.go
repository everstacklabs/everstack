package loghistory

// SetScopeHistoryBatch changes how many subqueries one history query holds,
// so tests can force the multi-query merge.
func SetScopeHistoryBatch(n int) (restore func()) {
	old := scopeHistoryBatch
	scopeHistoryBatch = n
	return func() { scopeHistoryBatch = old }
}
