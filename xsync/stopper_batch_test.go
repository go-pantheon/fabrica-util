package xsync

import (
	"errors"
	"runtime"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
)

type batchEvents chan int

func (events batchEvents) record(id int) func() error {
	return func() error {
		events <- id
		return nil
	}
}

func (events batchEvents) check(t *testing.T, want ...int) {
	t.Helper()
	synctest.Wait()

	got := make([]int, len(events))
	for i := range got {
		got[i] = <-events
	}

	assert.ElementsMatch(t, want, got)
}

func holdBatch(release <-chan struct{}) func() error {
	return func() error {
		<-release
		return nil
	}
}

func TestStopperBatchQuickIgnoresPreviousExit(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		s := NewStopper(0, WithQuickStop())
		old := make(chan struct{})
		next := make(chan struct{})
		events := make(batchEvents, 4)

		s.GoAndStop("held", holdBatch(old), events.record(1))
		s.Go("first exit", func() error { return nil })
		events.check(t, 1)

		s.GoAndStop("next", holdBatch(next), events.record(2))
		s.GoWaitStop("observer", events.record(3))
		events.check(t)
		close(old)
		events.check(t)
		close(next)
		events.check(t, 2, 3)
	})
}

func TestStopperBatchFinalConcurrentRegistrations(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		s := NewStopper(0, WithFinalStop())
		start := make(chan struct{})
		group := make(chan struct{})
		last := make(chan struct{})
		events := make(batchEvents, 16)
		want := []int{1, 2, 3, 4, 5, 6, 7, 8}

		for _, id := range want {
			go func() {
				<-start
				s.GoAndStop("group", holdBatch(group), events.record(id))
			}()
		}

		s.Go("last", holdBatch(last))
		close(start)
		events.check(t)
		close(group)
		assert.NoError(t, s.Stop(t.Context()))
		events.check(t)
		close(last)
		events.check(t, want...)
	})
}

func TestStopperBatchEarlyAndLateWaiters(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		s := NewStopper(0)
		events := make(batchEvents, 4)
		resume := make(chan struct{})
		next := make(chan struct{})

		s.GoWaitStop("early", events.record(1))
		events.check(t)
		s.Go("first", func() error { return nil })
		events.check(t, 1)

		s.GoWaitStop("late", func() error {
			events <- 2

			<-resume

			s.Go("reentrant", holdBatch(next))
			s.GoWaitStop("next", events.record(3))

			return nil
		})
		events.check(t, 2)
		close(resume)
		events.check(t)
		close(next)
		events.check(t, 3)
	})
}

func TestStopperBatchExceptionalExits(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		s := NewStopper(0)
		events := make(batchEvents, 8)
		failure := errors.New("task failed")
		filter := func(err error) bool {
			assert.ErrorIs(t, err, failure)
			events <- 1

			return true
		}

		s.GoAndStop("panic", func() error { panic(failure) }, events.record(2), filter)
		events.check(t, 1, 2)
		s.Go("error", func() error { return failure }, filter)
		s.GoWaitStop("error done", events.record(3))
		events.check(t, 1, 3)
		s.GoAndStop("exit", func() error {
			runtime.Goexit()
			return nil
		}, events.record(4), filter)
		events.check(t, 4)
	})
}
