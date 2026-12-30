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

// SetSWRHitObserverForTest installs concurrency-safe fresh/stale hit observers on SWRCoordinator.
func SetSWRHitObserverForTest(c *SWRCoordinator, onFreshHit, onStaleHit func(domain string)) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.onFreshHit = onFreshHit
	c.onStaleHit = onStaleHit
	c.mu.Unlock()
}
