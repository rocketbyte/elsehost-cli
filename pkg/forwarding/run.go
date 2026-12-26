package forwarding

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/rocketbyte/elsehost-cli/pkg/url"
)

const (
	// destinationWaitTimeout is how long a connection accepted from the source
	// waits for a destination while the destination reconnects. Connections
	// keep working across a short reconnect instead of being refused.
	destinationWaitTimeout = 30 * time.Second
	// drainTimeout is how long connections that were opened through a replaced
	// destination may keep using it before it's shut down.
	drainTimeout = 5 * time.Minute
	// maximumReconnectDelay caps the growing delay between attempts to
	// reconnect a destination.
	maximumReconnectDelay = autoReconnectInterval
)

// activeDestination is a connected destination endpoint, shared by the
// connections forwarded through it.
type activeDestination struct {
	// endpoint is the destination endpoint.
	endpoint Endpoint
	// openLock serializes calls to the endpoint's Open method, which isn't
	// safe for concurrent use.
	openLock sync.Mutex
	// connections tracks the connections forwarded through the endpoint.
	connections sync.WaitGroup
	// failures receives the first error from opening a connection.
	failures chan error
}

// newActiveDestination wraps a connected destination endpoint.
func newActiveDestination(endpoint Endpoint) *activeDestination {
	return &activeDestination{endpoint: endpoint, failures: make(chan error, 1)}
}

// open opens a connection through the endpoint.
func (d *activeDestination) open() (net.Conn, error) {
	d.openLock.Lock()
	defer d.openLock.Unlock()
	return d.endpoint.Open()
}

// fail reports that the endpoint failed to open a connection.
func (d *activeDestination) fail(err error) {
	select {
	case d.failures <- err:
	default:
	}
}

// destinationSwitch hands the current destination to connections accepted from
// the source. Connections accepted while there's no destination wait for one.
type destinationSwitch struct {
	// lock guards the fields below.
	lock sync.Mutex
	// current is the current destination, if any.
	current *activeDestination
	// changed is closed (and replaced) whenever current changes.
	changed chan struct{}
	// closed indicates that no more destinations will be set.
	closed bool
}

// newDestinationSwitch creates a switch without a destination.
func newDestinationSwitch() *destinationSwitch {
	return &destinationSwitch{changed: make(chan struct{})}
}

// set makes destination (which may be nil) the current destination.
func (s *destinationSwitch) set(destination *activeDestination) {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.current = destination
	close(s.changed)
	s.changed = make(chan struct{})
}

// close wakes connections that are waiting, which then give up.
func (s *destinationSwitch) close() {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.closed = true
	s.current = nil
	close(s.changed)
	s.changed = make(chan struct{})
}

// acquire returns the current destination, waiting up to timeout for one, and
// registers a connection with it. It returns nil if there's no destination in
// time. A non-nil result must be released with its connections' Done method.
func (s *destinationSwitch) acquire(ctx context.Context, timeout time.Duration) *activeDestination {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		s.lock.Lock()
		if s.closed {
			s.lock.Unlock()
			return nil
		}
		if s.current != nil {
			destination := s.current
			// Registering under the lock guarantees that a destination that's
			// replaced afterward sees this connection when it drains.
			destination.connections.Add(1)
			s.lock.Unlock()
			return destination
		}
		changed := s.changed
		s.lock.Unlock()
		select {
		case <-changed:
		case <-timer.C:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

// reconnectDelay returns the delay before the next attempt to reconnect after
// the given number of consecutive failures: none for the first, then growing
// to maximumReconnectDelay.
func reconnectDelay(failures int) time.Duration {
	if failures <= 0 {
		return 0
	}
	delay := time.Second << min(failures-1, 4)
	return min(delay, maximumReconnectDelay)
}

// run is the main run loop for the controller, managing connectivity and
// forwarding.
//
// The source (the side that listens) stays open while the destination (the
// side that dials) reconnects: connections accepted in the meantime wait for
// the new destination. A reconnect request (see resume) connects a new
// destination before replacing the old one, so that connections already open
// through the old one can finish.
func (c *controller) run(ctx context.Context, source, destination Endpoint) {
	// Log run loop entry.
	c.logger.Debug("Run loop commencing")

	// Track the destination handed to connections, the ones being drained,
	// and the loop that accepts connections from the source.
	destinations := newDestinationSwitch()
	var current *activeDestination
	if destination != nil {
		current = newActiveDestination(destination)
		destinations.set(current)
	}
	var draining sync.WaitGroup
	var acceptErrors chan error

	// Defer resource and state cleanup.
	defer func() {
		// Stop handing out destinations, then shut down the endpoints, which
		// ends the connections that use them and unblocks the accept loop.
		destinations.close()
		if source != nil {
			source.Shutdown()
		}
		if acceptErrors != nil {
			<-acceptErrors
		}
		if current != nil {
			current.endpoint.Shutdown()
		}
		draining.Wait()

		// Reset the state.
		c.stateLock.Lock()
		c.state = &State{
			Session:          c.session,
			SourceState:      &EndpointState{},
			DestinationState: &EndpointState{},
		}
		c.stateLock.Unlock()

		// Log run loop termination.
		c.logger.Debug("Run loop terminated")

		// Signal completion.
		close(c.done)
	}()

	// wait waits for the given delay, returning false if cancelled.
	wait := func(delay time.Duration) bool {
		if delay <= 0 {
			return ctx.Err() == nil
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(delay):
			return true
		}
	}

	// connectDestination connects a new destination endpoint.
	connectDestination := func() (Endpoint, error) {
		return connect(
			ctx,
			c.logger.Sublogger("destination"),
			c.session.Destination,
			"",
			c.session.Identifier,
			c.session.Version,
			c.mergedDestinationConfiguration,
			false,
		)
	}

	// The state object that connections update. It's only replaced when the
	// loop exits, so that connection counts stay accurate across reconnects.
	c.stateLock.Lock()
	state := c.state
	c.stateLock.Unlock()

	// failSource records a source failure. A source that fails again soon after
	// it started waits before it's connected again; one that had been working
	// is connected again at once. It returns false if cancelled.
	var sourceStarted time.Time
	var sourceFailures int
	failSource := func(err error) bool {
		c.restartSource(&source, state, err)
		if time.Since(sourceStarted) >= autoReconnectInterval {
			sourceFailures = 0
		}
		sourceFailures++
		return sourceFailures == 1 || wait(autoReconnectInterval)
	}

	// Loop until cancelled.
	var destinationFailures int
	for {
		// Ensure that the source is connected and accepting connections.
		if source == nil {
			c.stateLock.Lock()
			state.Status = Status_ConnectingSource
			c.stateLock.Unlock()
			var err error
			source, err = connect(
				ctx,
				c.logger.Sublogger("source"),
				c.session.Source,
				"",
				c.session.Identifier,
				c.session.Version,
				c.mergedSourceConfiguration,
				true,
			)
			c.stateLock.Lock()
			state.SourceState.Connected = (source != nil)
			if err != nil {
				state.LastError = fmt.Errorf("unable to connect to source: %w", err).Error()
			}
			c.stateLock.Unlock()
			if err != nil {
				if !wait(autoReconnectInterval) {
					return
				}
				continue
			}
		}
		if acceptErrors == nil {
			// Open a lazy listener now, so that a session whose address is
			// taken reports that instead of appearing to forward.
			if listener, ok := source.(LazyListener); ok {
				if err := listener.Listen(); err != nil {
					c.restartSource(&source, state, fmt.Errorf("unable to listen on source: %w", err))
					if !wait(autoReconnectInterval) {
						return
					}
					continue
				}
			}
			sourceStarted = time.Now()
			acceptErrors = make(chan error, 1)
			go c.accept(ctx, source, destinations, state, acceptErrors)
		}

		// Ensure that a destination is connected.
		if current == nil {
			if !wait(reconnectDelay(destinationFailures)) {
				return
			}
			c.stateLock.Lock()
			state.Status = Status_ConnectingDestination
			c.stateLock.Unlock()
			endpoint, err := connectDestination()
			if err != nil {
				destinationFailures++
				c.stateLock.Lock()
				state.DestinationState.Connected = false
				state.LastError = fmt.Errorf("unable to connect to destination: %w", err).Error()
				c.stateLock.Unlock()
				continue
			}
			destinationFailures = 0
			current = newActiveDestination(endpoint)
			destinations.set(current)
		}

		// Report that connections are being forwarded.
		c.stateLock.Lock()
		state.Status = Status_ForwardingConnections
		state.SourceState.Connected = true
		state.DestinationState.Connected = true
		state.LastError = ""
		c.stateLock.Unlock()
		c.logger.Debug("Forwarding connections")

		// Wait for cancellation, a failure, or a reconnect request.
		select {
		case <-ctx.Done():
			c.logger.Debug("Run loop cancelled")
			return
		case err := <-acceptErrors:
			acceptErrors = nil
			if !failSource(fmt.Errorf("unable to accept connection: %w", err)) {
				return
			}
		case err := <-source.TransportErrors():
			source.Shutdown()
			<-acceptErrors
			acceptErrors = nil
			if !failSource(fmt.Errorf("source transport failure: %w", err)) {
				return
			}
		case err := <-current.endpoint.TransportErrors():
			c.dropDestination(destinations, &current, state, fmt.Errorf("destination transport failure: %w", err))
		case err := <-current.failures:
			c.dropDestination(destinations, &current, state, fmt.Errorf("unable to open forwarding connection: %w", err))
		case <-c.reconnect:
			if c.session.Destination.Protocol != url.Protocol_Local {
				// Connect the new destination first, and keep using the old
				// one if that fails.
				c.logger.Info("Reconnecting destination")
				endpoint, err := connectDestination()
				if err != nil {
					c.stateLock.Lock()
					state.LastError = fmt.Errorf("unable to reconnect destination: %w", err).Error()
					c.stateLock.Unlock()
					c.logger.Warn("Unable to reconnect destination:", err)
					continue
				}
				replaced := current
				current = newActiveDestination(endpoint)
				destinations.set(current)
				draining.Add(1)
				go func() {
					defer draining.Done()
					c.drain(ctx, replaced)
				}()
			} else if c.session.Source.Protocol != url.Protocol_Local {
				// A remote listener can't be opened twice, so it's replaced.
				c.logger.Info("Reconnecting source")
				source.Shutdown()
				<-acceptErrors
				acceptErrors = nil
				source = nil
			}
		}
	}
}

// restartSource records a source failure and clears the source so that it's
// connected again. The accept loop must have exited.
func (c *controller) restartSource(source *Endpoint, state *State, err error) {
	c.logger.Debug("Source failure:", err)
	(*source).Shutdown()
	*source = nil
	c.stateLock.Lock()
	state.Status = Status_ConnectingSource
	state.SourceState.Connected = false
	state.LastError = err.Error()
	c.stateLock.Unlock()
}

// dropDestination records a destination failure and stops handing out the
// destination, which is shut down. Connections accepted until the next one is
// connected wait for it.
func (c *controller) dropDestination(destinations *destinationSwitch, current **activeDestination, state *State, err error) {
	c.logger.Debug("Destination failure:", err)
	destinations.set(nil)
	(*current).endpoint.Shutdown()
	*current = nil
	c.stateLock.Lock()
	state.DestinationState.Connected = false
	state.LastError = err.Error()
	c.stateLock.Unlock()
}

// drain shuts down a replaced destination once the connections that use it
// have closed, or after drainTimeout, or when the run loop ends.
func (c *controller) drain(ctx context.Context, destination *activeDestination) {
	closed := make(chan struct{})
	go func() {
		destination.connections.Wait()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(drainTimeout):
		c.logger.Debug("Closing connections through the replaced destination")
	case <-ctx.Done():
	}
	destination.endpoint.Shutdown()
}

// accept accepts connections from the source and forwards each one through the
// current destination, until accepting fails. It reports that failure on
// errors (which is buffered) and returns.
func (c *controller) accept(ctx context.Context, source Endpoint, destinations *destinationSwitch, state *State, errors chan<- error) {
	// Create auditor functions to track data transfer.
	incomingAuditor := func(amount uint64) {
		c.stateLock.Lock()
		state.TotalInboundData += amount
		c.stateLock.Unlock()
	}
	outgoingAuditor := func(amount uint64) {
		c.stateLock.Lock()
		state.TotalOutboundData += amount
		c.stateLock.Unlock()
	}

	for {
		incoming, err := source.Open()
		if err != nil {
			errors <- err
			return
		}
		go func() {
			// Wait for a destination, if one is reconnecting.
			destination := destinations.acquire(ctx, destinationWaitTimeout)
			if destination == nil {
				incoming.Close()
				return
			}
			defer destination.connections.Done()

			// Open the outgoing connection to which we should forward.
			outgoing, err := destination.open()
			if err != nil {
				incoming.Close()
				destination.fail(err)
				return
			}

			// Track the connection while it's forwarded.
			c.stateLock.Lock()
			state.OpenConnections++
			state.TotalConnections++
			c.stateLock.Unlock()
			ForwardAndClose(ctx, incoming, outgoing, incomingAuditor, outgoingAuditor)
			c.stateLock.Lock()
			state.OpenConnections--
			c.stateLock.Unlock()
		}()
	}
}
