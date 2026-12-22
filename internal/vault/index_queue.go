package vault

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

const indexQueueWorkers = 2

type indexJob struct {
	node   *Node
	rev    int64
	gen    uint64
	ctx    context.Context
	cancel context.CancelFunc
}

// indexQueue is a deduplicating, cancellable asynchronous extraction queue.
// Each node has at most one latest queued/running job; scheduling a newer
// snapshot cancels the older one and invalidates its commit generation.
type indexQueue struct {
	v *Vault

	mu          sync.Mutex
	cond        *sync.Cond
	pending     map[string]*indexJob
	runningJobs map[string]*indexJob
	order       []string
	running     int
	latestGen   map[string]uint64
	nextGen     uint64
	notify      chan struct{}
	closed      bool
	rootCtx     context.Context
	rootCancel  context.CancelFunc
	workerWG    sync.WaitGroup
}

func newIndexQueue(v *Vault) *indexQueue {
	rootCtx, rootCancel := context.WithCancel(context.Background())
	q := &indexQueue{
		v:           v,
		pending:     map[string]*indexJob{},
		runningJobs: map[string]*indexJob{},
		latestGen:   map[string]uint64{},
		notify:      make(chan struct{}),
		rootCtx:     rootCtx,
		rootCancel:  rootCancel,
	}
	q.cond = sync.NewCond(&q.mu)
	for i := 0; i < indexQueueWorkers; i++ {
		q.workerWG.Add(1)
		go q.worker()
	}
	return q
}

func (q *indexQueue) signalLocked() {
	if q.notify != nil {
		close(q.notify)
	}
	q.notify = make(chan struct{})
	q.cond.Broadcast()
}

// Schedule enqueues or replaces the extraction job for node.
func (q *indexQueue) Schedule(node *Node) {
	if q == nil || node == nil || node.Kind != NodeKindDocument {
		return
	}
	snapshot := *node
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	if old, ok := q.pending[snapshot.ID]; ok {
		old.cancel()
		delete(q.pending, snapshot.ID)
	}
	if running, ok := q.runningJobs[snapshot.ID]; ok {
		running.cancel()
	}
	q.nextGen++
	gen := q.nextGen
	jobCtx, cancel := context.WithCancel(q.rootCtx)
	job := &indexJob{
		node:   &snapshot,
		rev:    snapshot.Rev,
		gen:    gen,
		ctx:    jobCtx,
		cancel: cancel,
	}
	q.latestGen[snapshot.ID] = gen
	q.pending[snapshot.ID] = job
	q.order = append(q.order, snapshot.ID)
	q.signalLocked()
	q.mu.Unlock()
}

// Cancel invalidates and cancels pending/running extraction for nodeID.
func (q *indexQueue) Cancel(nodeID string) {
	if q == nil || nodeID == "" {
		return
	}
	q.mu.Lock()
	q.nextGen++
	q.latestGen[nodeID] = q.nextGen
	if job, ok := q.pending[nodeID]; ok {
		job.cancel()
		delete(q.pending, nodeID)
	}
	if running, ok := q.runningJobs[nodeID]; ok {
		running.cancel()
	}
	q.signalLocked()
	q.mu.Unlock()
}

func (q *indexQueue) worker() {
	defer q.workerWG.Done()
	for {
		q.mu.Lock()
		var job *indexJob
		for {
			if q.closed {
				q.mu.Unlock()
				return
			}
			for len(q.order) > 0 {
				id := q.order[0]
				q.order = q.order[1:]
				candidate, ok := q.pending[id]
				if !ok {
					continue
				}
				if q.latestGen[id] != candidate.gen {
					delete(q.pending, id)
					candidate.cancel()
					continue
				}
				delete(q.pending, id)
				job = candidate
				break
			}
			if job != nil {
				break
			}
			q.cond.Wait()
		}
		q.running++
		q.runningJobs[job.node.ID] = job
		q.mu.Unlock()

		q.run(job)

		q.mu.Lock()
		if q.runningJobs[job.node.ID] == job {
			delete(q.runningJobs, job.node.ID)
		}
		q.running--
		q.signalLocked()
		q.mu.Unlock()
	}
}

func (q *indexQueue) run(job *indexJob) {
	if job == nil || job.node == nil || q.v == nil {
		return
	}
	if job.ctx.Err() != nil {
		job.cancel()
		return
	}
	runCtx := job.ctx
	var timeoutCancel context.CancelFunc
	if timeout := q.v.ExtractionTimeout(); timeout > 0 {
		runCtx, timeoutCancel = context.WithTimeout(job.ctx, timeout)
		defer timeoutCancel()
	}
	extracted, err := q.v.extractNodeContent(runCtx, job.node)
	if timeoutCancel != nil {
		timeoutCancel()
	}
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled):
			// Superseded by a newer snapshot or vault shutdown.
		case errors.Is(err, context.DeadlineExceeded) && job.ctx.Err() == nil:
			q.v.recordIndexWarning(job.node.ID, fmt.Errorf("extraction timed out after %s: %w", q.v.ExtractionTimeout(), err))
		default:
			q.v.recordIndexWarning(job.node.ID, err)
		}
		job.cancel()
		return
	}
	if job.ctx.Err() != nil {
		job.cancel()
		return
	}
	idx := buildFullDocumentIndex(q.v, job.node, extracted)

	q.mu.Lock()
	if q.closed || q.latestGen[job.node.ID] != job.gen {
		q.mu.Unlock()
		job.cancel()
		return
	}
	if q.v.index == nil {
		q.mu.Unlock()
		job.cancel()
		return
	}
	err = q.v.index.UpsertDocumentIndex(context.Background(), idx)
	q.mu.Unlock()
	job.cancel()
	if err != nil {
		q.v.recordIndexWarning(job.node.ID, err)
		return
	}
	if len(extracted.Warnings) > 0 {
		q.v.recordIndexWarning(job.node.ID, errors.New(strings.Join(extracted.Warnings, "; ")))
		return
	}
	q.v.clearIndexWarning(job.node.ID)
}

// CancelAll cancels and invalidates every pending and running job.
func (q *indexQueue) CancelAll() {
	if q == nil {
		return
	}
	q.mu.Lock()
	for id, job := range q.pending {
		job.cancel()
		delete(q.pending, id)
		q.nextGen++
		q.latestGen[id] = q.nextGen
	}
	for id, job := range q.runningJobs {
		job.cancel()
		q.nextGen++
		q.latestGen[id] = q.nextGen
	}
	q.order = nil
	q.signalLocked()
	q.mu.Unlock()
}

// Wait blocks until all queued and running extraction jobs have completed.
func (q *indexQueue) Wait(ctx context.Context) error {
	if q == nil {
		return nil
	}
	for {
		q.mu.Lock()
		if len(q.pending) == 0 && q.running == 0 {
			q.mu.Unlock()
			return nil
		}
		ch := q.notify
		q.mu.Unlock()
		if ctx == nil {
			<-ch
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}

// Close cancels all jobs, waits for workers to exit, and rejects new work.
func (q *indexQueue) Close() {
	if q == nil {
		return
	}
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		q.workerWG.Wait()
		return
	}
	q.closed = true
	q.rootCancel()
	for id, job := range q.pending {
		job.cancel()
		delete(q.pending, id)
	}
	for _, job := range q.runningJobs {
		job.cancel()
	}
	q.order = nil
	q.signalLocked()
	q.mu.Unlock()
	q.workerWG.Wait()
}
