package store

// HoldWriterForTest takes the single writer until the returned func runs.
func (s *Store) HoldWriterForTest() func() {
	s.writeMu.Lock()
	return s.writeMu.Unlock
}

// TaskGroupCostsForTest lets a query-counting DBTX observe the complete read.
var TaskGroupCostsForTest = taskGroupCosts
