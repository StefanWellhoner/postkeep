package postkeep

// SetReplayPaging shrinks the ReplayMatching list page and batch sizes so
// tests can cover paging and multi-batch runs; the returned func restores
// them.
func SetReplayPaging(listPage, batch int) func() {
	oldList, oldBatch := replayListPage, replayBatchSize
	replayListPage, replayBatchSize = listPage, batch
	return func() { replayListPage, replayBatchSize = oldList, oldBatch }
}
