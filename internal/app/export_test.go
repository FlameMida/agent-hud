package app

// LockProfileWriteForTest acquires RenderService's write-side profile cache mutex
// and returns an unlock function, enabling deterministic tests that prove RenderFallback
// never blocks on the profile write lock.
func LockProfileWriteForTest(s *RenderService) func() {
	s.profileWriteMu.Lock()
	return func() {
		s.profileWriteMu.Unlock()
	}
}
