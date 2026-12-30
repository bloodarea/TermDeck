// Adaptive download sampling and per-session SSH connection accounting.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Reserve before authentication and release only after the transport closes.
package transfer

import (
	"sync"
	"time"
)

// Both transfer slots reuse the same primary SSH transport.
func (m *Manager) reserveExtra(id string) (func(), bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.extraInUse[id] >= m.maxParallelConnections-1 {
		return nil, false
	}
	if m.extraInUse == nil {
		m.extraInUse = make(map[string]int)
	}
	m.extraInUse[id]++
	return sync.OnceFunc(func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.extraInUse[id]--
		if m.extraInUse[id] == 0 {
			delete(m.extraInUse, id)
		}
	}), true
}

type leasedConnection struct {
	ExtraFileSystem
	release func()
}

func (c leasedConnection) Close() error { defer c.release(); return c.ExtraFileSystem.Close() }

func (r *parallelRun) grow(n int) bool {
	for range n {
		if r.ctx.Err() != nil || r.next.Load() >= int64(r.state.units) {
			return false
		}
		release, ok := r.m.reserveExtra(r.j.SessionID)
		if !ok {
			break
		}
		fs, err := r.m.extra(r.ctx, r.j.SessionID)
		if err != nil || fs == nil {
			release()
			return false
		}
		conn := leasedConnection{fs, release}
		if r.ctx.Err() != nil || r.next.Load() >= int64(r.state.units) || r.startWorker(fs, conn) != nil {
			_ = conn.Close()
			return false
		}
	}
	return true
}

type sampler struct {
	bytes       int64
	at          time.Time
	speed       float64
	probingFrom int
	cooldown    int
}

// target returns the desired number of workers including the primary. The first
// interval establishes throughput. Only a subsequent interval tests the gain.
func (s *sampler) target(now time.Time, done, total int64, active, limit int, gain float64, epoch time.Duration) int {
	speed := float64(done-s.bytes) / now.Sub(s.at).Seconds()
	s.bytes, s.at = done, now
	previous := s.speed
	s.speed = speed
	if s.probingFrom > 0 {
		base := s.probingFrom
		s.probingFrom = 0
		if speed < previous*(1+gain) {
			s.cooldown = 2
			s.speed = 0
			return base
		}
	} else if active > 1 && speed < previous*(1-gain) {
		s.cooldown = 2
		s.speed = 0
		return (active + 1) / 2
	}
	if s.cooldown > 0 {
		s.cooldown--
		return active
	}
	if speed <= 0 || float64(total-done) <= speed*epoch.Seconds() {
		return active
	}
	return min(2*active, limit)
}

func (r *parallelRun) control(baseline int64) {
	window := r.m.parallelWindow
	if window <= 0 {
		window = defaultParallelWindow
	}
	epoch := 2 * window
	s := sampler{bytes: baseline, at: time.Now()}
	timer := time.NewTimer(epoch)
	defer timer.Stop()
	for {
		select {
		case <-r.exhausted:
			return
		case <-r.ctx.Done():
			return
		case <-timer.C:
		}
		active := 1 + len(r.retire)
		done := r.completed()
		target := s.target(time.Now(), done, r.state.total, active, r.m.maxParallelConnections, r.m.minParallelGain, epoch)
		if target > active {
			ok := r.grow(target - active)
			if !ok || len(r.retire) == active-1 {
				// Roll back partial batches too. Avoid repeated authentication each tick.
				target = active
				s.cooldown = 2
			} else {
				s.probingFrom = active
			}
			// SSH handshakes can span multiple windows. Start a fresh interval.
			s.bytes, s.at = r.completed(), time.Now()
		}
		for len(r.retire)+1 > target {
			i := len(r.retire) - 1
			close(r.retire[i])
			r.retire = r.retire[:i]
		}
		timer.Reset(epoch)
	}
}
