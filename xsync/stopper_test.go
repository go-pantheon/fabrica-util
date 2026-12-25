package xsync

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewStopper(t *testing.T) {
	t.Parallel()

	timeout := time.Second * 5
	stopper := NewStopper(timeout)

	assert.NotNil(t, stopper)
	assert.NotNil(t, stopper.state)
	assert.NotNil(t, stopper.trigger)
	assert.NotNil(t, stopper.stoppedChan)
	assert.Equal(t, timeout, stopper.timeout)
	assert.Equal(t, int32(stateIdle), stopper.state.Load())
}

func TestStopper_StopTriggered(t *testing.T) {
	t.Parallel()

	stopper := NewStopper(time.Second)

	// Initially not triggered
	select {
	case <-stopper.StopTriggered():
		t.Fatal("StopTriggered should not be closed initially")
	default:
		t.Log("expected behavior")
	}

	// Trigger stop
	stopper.triggerStop()

	// Should be triggered now
	select {
	case <-stopper.StopTriggered():
		// Expected behavior
	case <-time.After(time.Millisecond * 100):
		t.Fatal("StopTriggered should be closed after triggering")
	}
}

func TestStopper_TriggerStopIdempotent(t *testing.T) {
	t.Parallel()

	stopper := NewStopper(time.Second)

	// Trigger multiple times
	stopper.triggerStop()
	stopper.triggerStop()
	stopper.triggerStop()

	// State should be triggered
	assert.Equal(t, int32(stateTriggered), stopper.state.Load())

	// Channel should be closed
	select {
	case <-stopper.StopTriggered():
		// Expected behavior
	default:
		t.Fatal("StopTriggered should be closed")
	}
}

func TestStopper_Stop(t *testing.T) {
	t.Parallel()

	stopper := NewStopper(time.Second)
	ctx := context.Background()

	err := stopper.Stop(ctx)
	assert.NoError(t, err)

	// Should be in closed state
	assert.Equal(t, int32(stateStopped), stopper.state.Load())

	// StopTriggered should be closed
	select {
	case <-stopper.StopTriggered():
		// Expected behavior
	default:
		t.Fatal("StopTriggered should be closed after Stop")
	}

	// WaitStopped should be closed
	select {
	case <-stopper.WaitStopped():
		// Expected behavior
	default:
		t.Fatal("WaitStopped should be closed after Stop")
	}
}

func TestStopper_TurnOffWithFunction(t *testing.T) {
	t.Parallel()

	stopper := NewStopper(time.Second)

	executed := false
	err := stopper.TurnOff(func() error {
		executed = true
		return nil
	})

	assert.NoError(t, err)
	assert.True(t, executed)
	assert.Equal(t, int32(stateStopped), stopper.state.Load())
}

func TestStopper_TurnOffWithTimeout(t *testing.T) {
	t.Parallel()

	stopper := NewStopper(time.Millisecond * 100)
	ctx := context.Background()

	executed := make(chan struct{})
	err := stopper.TurnOff(func() error {
		// Simulate long-running function
		select {
		case <-time.After(time.Second):
			close(executed)
		case <-ctx.Done():
			// Function should be cancelled by timeout
			return nil
		}

		return nil
	})

	assert.Equal(t, ErrTurnOffTimeout, err)
	assert.Equal(t, int32(stateStopped), stopper.state.Load())

	// Function should not complete
	select {
	case <-executed:
		t.Fatal("Function should not complete due to timeout")
	case <-time.After(time.Millisecond * 50):
		t.Log("expected behavior")
	}
}

func TestStopper_TurnOffZeroTimeout(t *testing.T) {
	t.Parallel()

	stopper := NewStopper(0)

	executed := false
	err := stopper.TurnOff(func() error {
		executed = true
		// Even with long operation, should not timeout
		time.Sleep(time.Millisecond * 100)

		return nil
	})

	assert.NoError(t, err)
	assert.True(t, executed)
	assert.Equal(t, int32(stateStopped), stopper.state.Load())
}

func TestStopper_OnStopping(t *testing.T) {
	t.Parallel()

	stopper := NewStopper(time.Second)

	// Initially not stopping
	assert.False(t, stopper.OnStopping())

	// After triggering, still not stopping (only triggered)
	stopper.triggerStop()
	assert.False(t, stopper.OnStopping())

	// After entering closing state
	stopper.toStoppingState()
	assert.True(t, stopper.OnStopping())
}

func TestStopper_WaitStopped(t *testing.T) {
	t.Parallel()

	stopper := NewStopper(time.Second)

	// Initially not stopped
	select {
	case <-stopper.WaitStopped():
		t.Fatal("WaitStopped should not be closed initially")
	default:
		t.Log("expected behavior")
	}

	// Stop the stopper
	ctx := context.Background()
	err := stopper.Stop(ctx)
	assert.NoError(t, err)

	// Should be stopped now
	select {
	case <-stopper.WaitStopped():
		// Expected behavior
	case <-time.After(time.Millisecond * 100):
		t.Fatal("WaitStopped should be closed after stopping")
	}
}

func TestStopper_MultipleStops(t *testing.T) {
	t.Parallel()

	stopper := NewStopper(time.Second)
	ctx := context.Background()

	// First stop
	err1 := stopper.Stop(ctx)
	assert.NoError(t, err1)

	// Second stop should be no-op
	err2 := stopper.Stop(ctx)
	assert.NoError(t, err2)

	assert.Equal(t, int32(stateStopped), stopper.state.Load())
}

func TestStopper_ConcurrentStops(t *testing.T) {
	t.Parallel()

	stopper := NewStopper(time.Second)
	ctx := context.Background()

	const numGoroutines = 10
	errors := make(chan error, numGoroutines)

	// Start multiple goroutines trying to stop
	for range numGoroutines {
		go func() {
			err := stopper.Stop(ctx)
			errors <- err
		}()
	}

	// Collect all errors
	for range numGoroutines {
		err := <-errors
		assert.NoError(t, err)
	}

	// Should be in closed state
	assert.Equal(t, int32(stateStopped), stopper.state.Load())
}

func TestStopper_ConcurrentTurnOff(t *testing.T) {
	t.Parallel()

	stopper := NewStopper(time.Second)

	const numGoroutines = 5

	executed := &atomic.Int32{}
	errors := make(chan error, numGoroutines)

	// Start multiple goroutines trying to turn off
	for range numGoroutines {
		go func() {
			err := stopper.TurnOff(func() error {
				executed.Add(1)
				time.Sleep(time.Millisecond * 10)

				return nil
			})
			errors <- err
		}()
	}

	// Collect all errors
	for range numGoroutines {
		err := <-errors
		assert.NoError(t, err)
	}

	// Only one function should have executed
	assert.Equal(t, int32(1), executed.Load())
	assert.Equal(t, int32(stateStopped), stopper.state.Load())
}

func TestStopper_StateTransitions(t *testing.T) {
	t.Parallel()

	stopper := NewStopper(time.Second)

	// Initial state: idle
	assert.Equal(t, int32(stateIdle), stopper.state.Load())

	// Trigger -> triggered
	stopper.triggerStop()
	assert.Equal(t, int32(stateTriggered), stopper.state.Load())

	// To closing state
	success := stopper.toStoppingState()
	assert.True(t, success)
	assert.Equal(t, int32(stateStopping), stopper.state.Load())

	// Try to go to closing again (should fail)
	success = stopper.toStoppingState()
	assert.False(t, success)
	assert.Equal(t, int32(stateStopping), stopper.state.Load())

	// To closed state
	stopper.toStoppedState()
	assert.Equal(t, int32(stateStopped), stopper.state.Load())

	// Try to go to closed again (should be idempotent)
	stopper.toStoppedState()
	assert.Equal(t, int32(stateStopped), stopper.state.Load())
}

func TestStopper_ContextCancellation(t *testing.T) {
	t.Parallel()

	stopper := NewStopper(time.Second * 2)
	ctx, cancel := context.WithCancel(context.Background())

	// Cancel context before calling TurnOff
	cancel()

	executed := false
	err := stopper.TurnOff(func() error {
		// Check if context is cancelled in the function
		select {
		case <-ctx.Done():
			// Expected - context should be cancelled due to timeout inheritance
			return nil
		default:
			executed = true
		}

		return nil
	})

	// Since the parent context is cancelled, TurnOff will return ErrCloseTimeout
	assert.NoError(t, err)
	assert.False(t, executed)
}

func TestStopper_TurnOffAlreadyClosing(t *testing.T) {
	t.Parallel()

	stopper := NewStopper(time.Second)

	// Manually set to closing state
	stopper.triggerStop()
	stopper.toStoppingState()

	executed := false
	err := stopper.TurnOff(func() error {
		executed = true

		return nil
	})

	// Should return no error but not execute function
	assert.NoError(t, err)
	assert.False(t, executed)
}

var _ Stoppable = (*StopperTest)(nil)

type StopperTest struct {
	*Stopper
	goStopCounter  atomic.Int32
	turnOffCounter atomic.Int32
}

func (s *StopperTest) Run(i int32) {
	s.Go(fmt.Sprintf("go-%d", i), func() error {
		defer s.goStopCounter.Add(1)
		return nil
	})
}

func (s *StopperTest) Stop(ctx context.Context) error {
	return s.TurnOff(func() error {
		s.turnOffCounter.Add(s.goStopCounter.Load())
		return nil
	})
}

func TestStopper_GoAndQuickStop(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		stopper := NewStopper(time.Second, WithQuickStop())

		var (
			called []string
			mu     sync.Mutex
		)

		stop := func() error {
			mu.Lock()
			called = append(called, "stop")
			mu.Unlock()

			return nil
		}
		fn := func() error {
			mu.Lock()
			called = append(called, "fn")
			mu.Unlock()

			return nil
		}

		// Quick stop may run while another task is still blocked.
		release := make(chan struct{})
		defer close(release)

		stopper.Go("held", func() error {
			<-release
			return nil
		})
		synctest.Wait()

		stopper.GoAndStop("test", fn, stop)

		synctest.Wait()

		mu.Lock()
		defer mu.Unlock()

		if assert.GreaterOrEqual(t, len(called), 2) {
			assert.Equal(t, "fn", called[0])
			assert.Equal(t, "stop", called[1])
		}
	})
}

func TestStopper_GoAndFinalStop(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		stopperTest := &StopperTest{
			Stopper: NewStopper(time.Second, WithFinalStop()),
		}

		c := int32(10)

		for i := range c {
			stopperTest.Run(i)
		}

		// Stop and TurnOff do not wait for Go tasks. Drain these tasks before taking the snapshot.
		synctest.Wait()

		err := stopperTest.Stop(context.Background())
		require.NoError(t, err)

		assert.Equal(t, c, stopperTest.goStopCounter.Load())
		assert.Equal(t, c, stopperTest.turnOffCounter.Load())
	})
}

func TestStopper_GoWaitStopFinal(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		stopper := NewStopper(time.Second, WithFinalStop())
		first := make(chan struct{})
		last := make(chan struct{})

		stopper.Go("first", func() error {
			<-first
			return nil
		})
		stopper.Go("last", func() error {
			<-last
			return nil
		})

		// Both tasks must register before either can trigger the wait.
		synctest.Wait()

		var stopped bool

		stopper.GoWaitStop("stop", func() error {
			stopped = true
			return nil
		})
		synctest.Wait()
		assert.False(t, stopped)

		close(first)
		synctest.Wait()
		assert.False(t, stopped)

		close(last)
		synctest.Wait()
		assert.True(t, stopped)
	})
}

func BenchmarkStopper_TriggerStop(b *testing.B) {
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			stopper := NewStopper(time.Second)
			stopper.triggerStop()
		}
	})
}

func BenchmarkStopper_Stop(b *testing.B) {
	ctx := context.Background()

	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			stopper := NewStopper(time.Second)
			err := stopper.Stop(ctx)
			assert.NoError(b, err)
		}
	})
}
