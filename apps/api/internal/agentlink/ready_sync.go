package agentlink

import "context"

// ReadySync keeps a single asynchronous synchronization pending for a Host
// connection. Only its observation loop calls Observe and Wait.
type ReadySync struct {
	healthy bool
	pending bool
	result  chan error
}

// Observe retries a failed synchronization on the next healthy observation.
// A healthy transition during an attempt marks a follow-up: settings saved
// while the Host was degraded may not have reached that attempt.
func (s *ReadySync) Observe(ctx context.Context, healthy bool, sync func() error) {
	s.pending = s.pending || (healthy && !s.healthy)
	s.healthy = healthy
	if s.result != nil {
		select {
		case err := <-s.result:
			s.pending = s.pending || err != nil
			s.result = nil
		default:
		}
	}
	if !healthy || !s.pending || s.result != nil || ctx.Err() != nil {
		return
	}
	s.pending = false
	result := make(chan error, 1)
	s.result = result
	go func() { result <- sync() }()
}

// Wait is called after cancelling the connection context.
func (s *ReadySync) Wait() {
	if s.result != nil {
		<-s.result
		s.result = nil
	}
}
