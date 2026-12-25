package sosgguf

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// burstPool runs a fixed set of worker goroutines that park on a sync.Cond when
// idle (0% CPU) and spin-synchronize via atomics during an active inference
// burst (WarmPrefix / Generate / ScoreCandidates), eliminating thousands of
// per-matvec goroutine spawns and OS futex wakeups.
type burstPool struct {
	workers int

	mu     sync.Mutex
	cond   *sync.Cond
	closed atomic.Bool

	active atomic.Bool
	gen    atomic.Uint64
	done   atomic.Int32
	fn     func(workerID, totalWorkers int)

	closeOnce sync.Once
}

func newBurstPool(workers int) *burstPool {
	if workers <= 1 {
		return &burstPool{workers: 1}
	}
	p := &burstPool{workers: workers}
	p.cond = sync.NewCond(&p.mu)
	for id := 0; id < workers-1; id++ {
		go p.workerLoop(id)
	}
	return p
}

func (p *burstPool) workerLoop(id int) {
	var seen uint64
	for {
		p.mu.Lock()
		for !p.active.Load() && !p.closed.Load() {
			p.cond.Wait()
		}
		isClosed := p.closed.Load()
		p.mu.Unlock()
		if isClosed {
			return
		}

		spins := 0
		for p.active.Load() {
			cur := p.gen.Load()
			if cur != seen {
				seen = cur
				fn := p.fn
				if fn != nil {
					fn(id, p.workers)
				}
				p.done.Add(1)
				spins = 0
				continue
			}
			spins++
			if spins&63 == 0 {
				runtime.Gosched()
			}
		}
	}
}

func (p *burstPool) beginBurst() {
	if p == nil || p.workers <= 1 {
		return
	}
	p.mu.Lock()
	p.active.Store(true)
	p.cond.Broadcast()
	p.mu.Unlock()
}

func (p *burstPool) endBurst() {
	if p == nil || p.workers <= 1 {
		return
	}
	p.mu.Lock()
	p.active.Store(false)
	p.mu.Unlock()
}

func (p *burstPool) dispatch(fn func(workerID, totalWorkers int)) {
	if p == nil || p.workers <= 1 {
		fn(0, 1)
		return
	}
	p.fn = fn
	p.done.Store(0)
	p.gen.Add(1)
	// Caller executes the last worker slice directly.
	fn(p.workers-1, p.workers)
	want := int32(p.workers - 1)
	spins := 0
	for p.done.Load() < want {
		spins++
		if spins&63 == 0 {
			runtime.Gosched()
		}
	}
	p.fn = nil
}

func (p *burstPool) close() {
	if p == nil || p.workers <= 1 {
		return
	}
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed.Store(true)
		p.active.Store(false)
		p.cond.Broadcast()
		p.mu.Unlock()
	})
}
