package scheduler

import (
	"sync"
	"time"

	"github.com/haijie/shipping-dispatch/internal/domain"
	"github.com/haijie/shipping-dispatch/internal/service"
)

// Scheduler is the background worker that scans for confirmation timeouts and
// stage deadline breaches, triggering automatic reassignment. It is safe for
// concurrent Stop calls and is fully deterministic when paired with a fake
// clock and a short interval.
type Scheduler struct {
	svc       *service.Service
	clock     domain.Clock
	interval  time.Duration
	mu        sync.Mutex
	stop      chan struct{}
	done      chan struct{}
	running   bool
	lastScan  time.Time
	recovered []string
}

// New constructs a scheduler that ticks at the given interval.
func New(svc *service.Service, clock domain.Clock, interval time.Duration) *Scheduler {
	return &Scheduler{
		svc:      svc,
		clock:    clock,
		interval: interval,
	}
}

// Start launches the background goroutine. It is a no-op if already running.
func (s *Scheduler) Start() {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.stop = make(chan struct{})
	s.done = make(chan struct{})
	s.running = true
	s.mu.Unlock()
	go s.run()
}

func (s *Scheduler) run() {
	defer close(s.done)
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			s.Tick()
		}
	}
}

// Tick performs a single scan synchronously. Exposed so tests can drive one
// iteration without waiting for the ticker.
func (s *Scheduler) Tick() []string {
	now := s.clock.Now()
	recovered := s.svc.ScanTimeouts(now)
	s.mu.Lock()
	s.lastScan = now
	if len(recovered) > 0 {
		s.recovered = append(s.recovered, recovered...)
	}
	s.mu.Unlock()
	return recovered
}

// Stop signals the background goroutine to exit and waits for it.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	s.running = false
	stop := s.stop
	done := s.done
	s.mu.Unlock()
	close(stop)
	<-done
}

// LastScan returns the timestamp of the most recent tick.
func (s *Scheduler) LastScan() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastScan
}

// Recovered returns the cumulative list of booking IDs recovered by the scheduler.
func (s *Scheduler) Recovered() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.recovered))
	copy(out, s.recovered)
	return out
}
