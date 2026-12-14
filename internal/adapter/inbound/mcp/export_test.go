package mcp

// HasCachedFrameForTest reports whether threadKey currently occupies a slot in Server.frames.
func HasCachedFrameForTest(s *Server, threadKey string) bool {
	s.frameMu.Lock()
	defer s.frameMu.Unlock()
	_, ok := s.frames[threadKey]
	return ok
}
