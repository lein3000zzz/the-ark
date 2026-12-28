package plugins

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// Run starts the plugins that are turned on, and returns once ctx ends. They go on until Close, as what is
// being read from them then still needs them.
func (s *Service) Run(ctx context.Context) {
	if s.host.Info().Configured {
		s.startAll(ctx)
	}

	<-ctx.Done()
}

func (s *Service) startAll(ctx context.Context) {
	plugins, err := s.store.InstalledPlugins(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error(ctx, "cannot tell which plugins to start", logging.Err(err))
		}

		return
	}

	for _, plugin := range plugins {
		if plugin.Enabled {
			s.startOne(ctx, plugin.ID)
		}
	}
}

// startOne starts a plugin, unless somebody has turned it off or started it since. One that does not start
// is treated as one that has crashed.
func (s *Service) startOne(ctx context.Context, id string) {
	leave, err := s.enter(ctx)
	if err != nil {
		return
	}
	defer leave()

	s.mu.Lock()

	if s.live[id] != nil {
		s.mu.Unlock()

		return
	}

	one := &life{}
	s.live[id] = one
	s.mu.Unlock()

	if wait, again := s.retry(ctx, id, one); again {
		s.group.Go(func() { s.keep(id, one, wait) })
	}
}

// Closing says that the server is about to end. No plugin starts from then on, not even one that is just
// starting, and those that run go on until Close.
func (s *Service) Closing() { s.end() }

// Close ends all plugins, at the same time, and waits for that.
func (s *Service) Close() {
	s.end()

	// Whoever has the turn may just be starting one.
	s.turn <- struct{}{}
	defer func() { <-s.turn }()

	s.mu.Lock()
	ids := make([]string, 0, len(s.live))

	for id := range s.live {
		ids = append(ids, id)
	}
	s.mu.Unlock()

	var ending sync.WaitGroup
	for _, id := range ids {
		ending.Go(func() { s.stop(id) })
	}

	ending.Wait()
	s.group.Wait()
}

// allowed says why a plugin must not run, if it must not.
func (s *Service) allowed(plugin domain.InstalledPlugin) error {
	if slices.Contains(s.builtin, plugin.ID) {
		return domain.Invalid("the plugin %q comes with The Ark, and no other can have its id", plugin.ID)
	}

	if missing := plugin.Missing(); len(missing) > 0 || plugin.Status == domain.ExternalPending {
		names := make([]string, len(missing))
		for i, permission := range missing {
			names[i] = string(permission)
		}

		if len(names) == 0 {
			return domain.Invalid("somebody has to approve the plugin first")
		}

		return domain.Invalid("somebody has to approve what the plugin asks for first: %s", strings.Join(names, ", "))
	}

	return nil
}

// launch starts a plugin and puts it into the registry. How that went is stored. Whoever calls it has the
// turn, and has made sure that it does not run.
func (s *Service) launch(ctx context.Context, plugin domain.InstalledPlugin) error {
	if err := s.allowed(plugin); err != nil {
		return err
	}

	err := s.begin(ctx, plugin)
	if err == nil {
		at := s.now().UTC()
		s.setStatus(ctx, plugin.ID, domain.ExternalRunning, "", &at)

		return nil
	}

	// The server ends, or somebody has left. That says nothing about the plugin.
	if ctx.Err() != nil || s.life.Err() != nil {
		return err
	}

	failed := startError(err)
	s.log.Warn(ctx, "a plugin does not run", "plugin", plugin.ID, "status", string(failed.Status), "reason", failed.Reason)
	s.setStatus(ctx, plugin.ID, failed.Status, failed.Reason, nil)

	return failed
}

func startError(err error) *domain.PluginStartError {
	var failed *domain.PluginStartError
	if errors.As(err, &failed) {
		return &domain.PluginStartError{Status: failed.Status, Reason: domain.CleanReason(failed.Reason)}
	}

	return &domain.PluginStartError{Status: domain.ExternalCrashed, Reason: domain.CleanReason(err.Error())}
}

func (s *Service) begin(ctx context.Context, plugin domain.InstalledPlugin) error {
	id := plugin.ID

	// A server that ends does not wait for a plugin to start.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	unlink := context.AfterFunc(s.life, cancel) //nolint:contextcheck // It is the other of the two that this ends with.
	defer unlink()

	runtime, err := s.host.Start(ctx, plugin, func() { s.registry.Unregister(id) })
	if err != nil {
		return err
	}

	if err := s.registry.Register(runtime.Plugin()); err != nil {
		runtime.Stop()

		return &domain.PluginStartError{Status: domain.ExternalCrashed, Reason: err.Error()}
	}

	select {
	case <-runtime.Done():
		// It was gone before it was registered, and nobody else takes it out again.
		s.registry.Unregister(id)

		if err := runtime.Err(); err != nil {
			return err
		}

		return &domain.PluginStartError{Status: domain.ExternalCrashed, Reason: "it has ended at once"}
	default:
	}

	s.mu.Lock()

	one := s.live[id]
	if one == nil {
		one = &life{}
		s.live[id] = one
	}

	one.runtime = runtime
	s.mu.Unlock()

	s.group.Go(func() {
		<-runtime.Done()
		s.ended(id, one, runtime)
	})

	return nil
}

// stop ends a plugin, and forgets how often it has crashed. It says whether it was running or about to.
func (s *Service) stop(id string) bool {
	s.mu.Lock()
	one := s.live[id]
	delete(s.live, id)
	s.mu.Unlock()

	if one == nil {
		return false
	}

	// Nothing new is asked of it from here on.
	s.registry.Unregister(id)

	if one.runtime != nil {
		one.runtime.Stop()
	}

	return true
}

// ended starts a plugin again that has ended by itself, after a while, unless that happens too often.
func (s *Service) ended(id string, one *life, runtime ports.PluginRuntime) {
	ctx := s.life

	leave, err := s.enter(ctx)
	if err != nil {
		return
	}

	wait, again := s.crashed(ctx, id, one, runtime)

	leave()

	if again {
		s.keep(id, one, wait)
	}
}

// keep tries to start a plugin after a while, and again until it runs or that is of no use.
func (s *Service) keep(id string, one *life, wait time.Duration) {
	ctx := s.life

	for again := true; again; {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}

		leave, err := s.enter(ctx)
		if err != nil {
			return
		}

		wait, again = s.retry(ctx, id, one)

		leave()
	}
}

// crashed notes that a plugin has ended, and says when to start it again.
func (s *Service) crashed(ctx context.Context, id string, one *life, runtime ports.PluginRuntime) (wait time.Duration, again bool) {
	s.mu.Lock()

	// Somebody has stopped it, or started it anew since.
	if s.live[id] != one || one.runtime != runtime {
		s.mu.Unlock()

		return 0, false
	}

	one.runtime = nil
	s.mu.Unlock()

	// It may have ended just before it was registered.
	s.registry.Unregister(id)

	reason := "it has ended"
	if err := runtime.Err(); err != nil {
		reason = err.Error()
	}

	return s.count(ctx, id, one, reason)
}

// count adds a crash, and gives up after too many.
func (s *Service) count(ctx context.Context, id string, one *life, reason string) (wait time.Duration, again bool) {
	defer s.changed()

	now := s.now()
	one.crashes = append(slices.DeleteFunc(one.crashes, func(at time.Time) bool { return now.Sub(at) >= crashWindow }), now)
	number := len(one.crashes)

	if number >= maxCrashes {
		s.log.Error(ctx, "a plugin crashes again and again", "plugin", id, "crashes", number, "reason", reason)
		s.forget(id, one)
		s.setStatus(ctx, id, domain.ExternalCrashed,
			domain.CleanReason(fmt.Sprintf("it was not started again after %d crashes within %s: %s", number, "5 minutes", reason)), nil)

		return 0, false
	}

	wait = s.firstRetry << (number - 1)

	s.log.Warn(ctx, "a plugin has crashed", "plugin", id, "crashes", number, "again_in", wait.String(), "reason", reason)
	s.setStatus(ctx, id, domain.ExternalCrashed, domain.CleanReason(reason), nil)

	return wait, true
}

func (s *Service) forget(id string, one *life) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.live[id] == one {
		delete(s.live, id)
	}
}

// retry starts a plugin that does not run although it should, and says when to try once more if that does not work.
func (s *Service) retry(ctx context.Context, id string, one *life) (wait time.Duration, again bool) {
	s.mu.Lock()
	current := s.live[id] == one && one.runtime == nil
	s.mu.Unlock()

	if !current {
		return 0, false
	}

	plugin, err := s.store.InstalledPlugin(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.forget(id, one)

			return 0, false
		}

		return s.firstRetry, ctx.Err() == nil
	}

	if !plugin.Enabled {
		s.forget(id, one)

		return 0, false
	}

	err = s.launch(ctx, plugin)

	var failed *domain.PluginStartError

	switch {
	case err == nil:
		s.changed()

		return 0, false
	case errors.As(err, &failed) && failed.Status == domain.ExternalCrashed:
		return s.count(ctx, id, one, failed.Reason)
	default:
		// Trying again does not make another program of it, nor does it allow it anything.
		s.forget(id, one)
		s.changed()

		return 0, false
	}
}
