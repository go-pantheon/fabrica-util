package xsync

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-pantheon/fabrica-util/errors"
)

var (
	// ErrIsStopped is returned when the stopper is already stopped
	ErrIsStopped = errors.New("stopper is already stopped")
	// ErrStopByTrigger is returned when stop is triggered
	ErrStopByTrigger = errors.New("stop by trigger")
	// ErrSignalStop is returned when the stopper is stopped by signal
	ErrSignalStop = errors.New("stop by signal")
	// ErrTurnOffTimeout is returned when the turn off function timed out
	ErrTurnOffTimeout = errors.New("turn off function timed out")
)

// Stoppable lifecycle stop manager interface
type Stoppable interface {
	StopTriggerable
	StopWaitable
	GoStopWaitable

	// Stop is the stop function should wrap the TurnOff function
	Stop(ctx context.Context) error
	// TurnOff executes the f function with timeout protection
	TurnOff(f func() error) error
}

// StopTriggerable trigger stop interface
type StopTriggerable interface {
	// StopTriggered returns channel that's stopped when stop is triggered
	StopTriggered() <-chan struct{}
}

type StopWaitable interface {
	// OnStopping checks if the stop process has started
	OnStopping() bool
	// WaitStopped blocks until the stopper has completed stopping
	WaitStopped() <-chan struct{}
}

// GoStopWaitable groups tasks registered before the batch completes. Final
// waits for all registered tasks, Quick for the first exit. Registration
// after completion starts a new batch, independent of manual Stop or TurnOff.
type GoStopWaitable interface {
	Go(msg string, fn func() error, filters ...func(err error) bool)
	// GoWaitStop runs fn once asynchronously. Before the first task it waits
	// for that batch. Between batches it observes the completed batch.
	GoWaitStop(msg string, fn func() error)
	// GoAndStop binds stop to the same batch as fn. Callbacks may run concurrently.
	GoAndStop(msg string, fn func() error, stop func() error, filters ...func(err error) bool)
}

type stopType int

const (
	stopTypeQuick stopType = iota
	stopTypeFinal
)

const (
	stateIdle = iota
	stateTriggered
	stateStopping
	stateStopped
)

var _ Stoppable = (*Stopper)(nil)

// Stopper implements graceful shutdown with timeout
type Stopper struct {
	mu sync.Mutex

	state       *atomic.Int32 // 0=idle, 1=triggered, 2=stopping, 3=stopped
	trigger     chan struct{} // closed when stop is triggered
	stoppedChan chan struct{} // closed when stopped

	stopType stopType
	done     chan struct{} // Open before the first task, nil between batches.
	active   int           // Final stop only.

	timeout time.Duration
}

type StopperOption func(*Stopper)

func WithFinalStop() StopperOption {
	return func(s *Stopper) {
		s.stopType = stopTypeFinal
	}
}

func WithQuickStop() StopperOption {
	return func(s *Stopper) {
		s.stopType = stopTypeQuick
	}
}

// NewStopper creates a new Stopper implements Stoppable interface
func NewStopper(timeout time.Duration, opts ...StopperOption) *Stopper {
	s := &Stopper{
		state:       &atomic.Int32{},
		trigger:     make(chan struct{}),
		stoppedChan: make(chan struct{}),
		timeout:     timeout,

		stopType: stopTypeFinal, // default to final stop
		done:     make(chan struct{}),
	}

	for _, opt := range opts {
		opt(s)
	}

	return s
}

func (s *Stopper) TurnOff(f func() error) (err error) {
	s.triggerStop()

	if !s.toStoppingState() {
		return nil // Already stopping or stopped
	}

	defer s.toStoppedState()

	if s.timeout <= 0 {
		return f()
	}

	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	defer cancel()

	done := make(chan struct{})

	Go("stopper.turnoff", func() error {
		defer close(done)

		if sterr := f(); sterr != nil {
			err = errors.Join(err, sterr)
		}

		return nil
	})

	select {
	case <-done:
		return err
	case <-ctx.Done():
		return ErrTurnOffTimeout
	}
}

// TriggerStop triggers the stop process (idempotent)
func (s *Stopper) triggerStop() {
	if s.state.CompareAndSwap(stateIdle, stateTriggered) {
		close(s.trigger)
	}
}

// StopTriggered returns a channel that's closed when stop is triggered
func (s *Stopper) StopTriggered() <-chan struct{} {
	return s.trigger
}

// Stop triggers the stop process
func (s *Stopper) Stop(ctx context.Context) error {
	return s.TurnOff(func() error {
		return nil
	})
}

// OnStopping checks if the stop process has started
func (s *Stopper) OnStopping() bool {
	return s.state.Load() >= stateStopping
}

// WaitStopped blocks until the stopper has completed stopping
func (s *Stopper) WaitStopped() <-chan struct{} {
	return s.stoppedChan
}

// stateToStopping attempts to transition to stopping state
func (s *Stopper) toStoppingState() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	currentState := s.state.Load()
	if currentState >= stateStopping {
		return false // Already stopping or stopped
	}

	return s.state.CompareAndSwap(currentState, stateStopping)
}

// stateToStopped transitions to stopped state
func (s *Stopper) toStoppedState() {
	if s.state.CompareAndSwap(stateStopping, stateStopped) {
		close(s.stoppedChan)
	}
}

func (s *Stopper) GoAndStop(msg string, fn func() error, stop func() error, filters ...func(err error) bool) {
	done := s.startTask(msg, fn, filters...)
	goAfterBatch(msg, done, stop)
}

func (s *Stopper) Go(msg string, fn func() error, filters ...func(err error) bool) {
	s.startTask(msg, fn, filters...)
}

// Register before launching so even a task that has not run yet counts toward final stop.
func (s *Stopper) startTask(msg string, fn func() error, filters ...func(err error) bool) <-chan struct{} {
	s.mu.Lock()

	if s.done == nil {
		s.done = make(chan struct{})
	}

	if s.stopType == stopTypeFinal {
		s.active++
	}

	done := s.done
	s.mu.Unlock()

	Go(msg, func() error {
		defer s.finishTask(done)
		return fn()
	}, filters...)

	return done
}

func (s *Stopper) finishTask(done <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// A quick-stop task can outlive its batch.
	if s.done != done {
		return
	}

	if s.stopType == stopTypeFinal {
		s.active--
		if s.active != 0 {
			return
		}
	}

	close(s.done)
	s.done = nil
}

func (s *Stopper) GoWaitStop(msg string, fn func() error) {
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()

	goAfterBatch(msg, done, fn)
}

func goAfterBatch(msg string, done <-chan struct{}, fn func() error) {
	Go(msg, func() error {
		if done != nil {
			<-done
		}

		return fn()
	})
}
