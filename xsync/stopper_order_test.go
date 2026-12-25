package xsync

import (
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestStopper_FinalGoAndStopAfterCompletion(t *testing.T) {
	t.Parallel()

	checkFinalCallback(t, func(s *Stopper, task, callback func() error) {
		s.Go("previous", func() error { return nil })
		synctest.Wait()

		s.GoAndStop("next", task, callback)
	})
}

func TestStopper_FinalGoBeforeFirstReturns(t *testing.T) {
	t.Parallel()

	checkFinalCallback(t, func(s *Stopper, task, callback func() error) {
		first := make(chan struct{})

		s.Go("first", func() error {
			<-first
			return nil
		})
		s.GoWaitStop("final", callback)
		synctest.Wait()

		// Go has returned, but the second worker may not have run yet.
		s.Go("second", task)
		close(first)
	})
}

func checkFinalCallback(t *testing.T, start func(*Stopper, func() error, func() error)) {
	t.Helper()

	synctest.Test(t, func(t *testing.T) {
		const attempts = 64

		var early, wrongCount int

		for range attempts {
			s := NewStopper(time.Second, WithFinalStop())
			release := make(chan struct{})

			var calls atomic.Int32

			start(s, func() error {
				<-release
				return nil
			}, func() error {
				calls.Add(1)
				return nil
			})

			synctest.Wait()

			if calls.Load() != 0 {
				early++
			}

			close(release)
			synctest.Wait()

			if calls.Load() != 1 {
				wrongCount++
			}
		}

		if early != 0 || wrongCount != 0 {
			t.Errorf("%d trials: final callback ran before task release in %d, count after release was not one in %d", attempts, early, wrongCount)
		}
	})
}
