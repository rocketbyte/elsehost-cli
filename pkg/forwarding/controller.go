package forwarding

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/rocketbyte/offload-runtime/pkg/encoding"
	"github.com/rocketbyte/offload-runtime/pkg/logging"
	"github.com/rocketbyte/offload-runtime/pkg/mutagen"
	"github.com/rocketbyte/offload-runtime/pkg/prompting"
	"github.com/rocketbyte/offload-runtime/pkg/state"
	"github.com/rocketbyte/offload-runtime/pkg/url"
)

const (
	// autoReconnectInterval is the period of time to wait before attempting an
	// automatic reconnect after disconnection or a failed reconnect.
	autoReconnectInterval = 15 * time.Second
)

// controller manages and executes a single session.
type controller struct {
	// logger is the controller logger.
	logger *logging.Logger
	// sessionPath is the path to the serialized session.
	sessionPath string
	// stateLock guards and tracks changes to session's Paused field and state.
	stateLock *state.TrackingLock
	// session encodes the associated session metadata. It is considered static
	// and safe for concurrent access except for its Paused field, for which
	// stateLock should be held. It should be saved to disk any time it is
	// modified.
	session *Session
	// mergedSourceConfiguration is the source-specific configuration object
	// (computed from the core configuration and source-specific overrides). It
	// is considered static and safe for concurrent access. It is a derived
	// field and not saved to disk.
	mergedSourceConfiguration *Configuration
	// mergedDestinationConfiguration is the destination-specific configuration
	// object (computed from the core configuration and destination-specific
	// overrides). It is considered static and safe for concurrent access. It is
	// a derived field and not saved to disk.
	mergedDestinationConfiguration *Configuration
	// state represents the current forwarding state.
	state *State
	// lifecycleLock guards access to disabled, cancel, and done. Only the
	// current holder of the lifecycle lock may set any of these fields or
	// invoke cancel. The forwarding loop may close done without holding the
	// lifecycle lock. Moreover, previous lifecycle lock holders may poll on
	// done after storing it in a separate variable and releasing the lifecycle
	// lock. Any code wishing to set these fields must first acquire the lock,
	// then cancel the forwarding loop and wait for it to complete before making
	// any changes.
	lifecycleLock sync.Mutex
	// disabled indicates that no more changes to the forwarding loop lifecycle
	// are allowed (i.e. no more forwarding loops can be started for this
	// controller). This is used by terminate and shutdown. It should only be
	// set to true once any existing forwarding loop has been stopped.
	disabled bool
	// cancel cancels the forwarding loop execution context. It should be nil if
	// and only if there is no forwarding loop running.
	cancel context.CancelFunc
	// done will be closed by the current forwarding loop when it exits.
	done chan struct{}
	// reconnect asks the forwarding loop to reconnect the session's remote
	// side, for example after the server's address changes. It's buffered so
	// that requests never block, and requests made while one is pending
	// collapse into it.
	reconnect chan struct{}
}

// newSession creates a new session and corresponding controller.
func newSession(
	ctx context.Context,
	logger *logging.Logger,
	tracker *state.Tracker,
	identifier string,
	source, destination *url.URL,
	configuration, configurationSource, configurationDestination *Configuration,
	name string,
	labels map[string]string,
	paused bool,
	prompter string,
) (*controller, error) {
	// Update status.
	prompting.Message(prompter, "Creating session...")

	// Set the session version.
	version := DefaultVersion

	// Compute the creation time and check that it's valid for Protocol Buffers.
	creationTime := timestamppb.Now()
	if err := creationTime.CheckValid(); err != nil {
		return nil, fmt.Errorf("unable to record creation time: %w", err)
	}

	// Compute merged endpoint configurations.
	mergedSourceConfiguration := MergeConfigurations(configuration, configurationSource)
	mergedDestinationConfiguration := MergeConfigurations(configuration, configurationDestination)

	// If the session isn't being created paused, then try to connect to the
	// endpoints. Before doing so, set up a deferred handler that will shut down
	// any endpoints that aren't handed off to the run loop due to errors.
	var sourceEndpoint, destinationEndpoint Endpoint
	var err error
	defer func() {
		if sourceEndpoint != nil {
			sourceEndpoint.Shutdown()
			sourceEndpoint = nil
		}
		if destinationEndpoint != nil {
			destinationEndpoint.Shutdown()
			destinationEndpoint = nil
		}
	}()
	if !paused {
		logger.Info("Connecting to source endpoint")
		sourceEndpoint, err = connect(
			ctx,
			logger.Sublogger("source"),
			source,
			prompter,
			identifier,
			version,
			mergedSourceConfiguration,
			true,
		)
		if err != nil {
			logger.Info("Source connection failure:", err)
			return nil, fmt.Errorf("unable to connect to source: %w", err)
		}
		logger.Info("Connecting to destination endpoint")
		destinationEndpoint, err = connect(
			ctx,
			logger.Sublogger("destination"),
			destination,
			prompter,
			identifier,
			version,
			mergedDestinationConfiguration,
			false,
		)
		if err != nil {
			logger.Info("Destination connection failure:", err)
			return nil, fmt.Errorf("unable to connect to destination: %w", err)
		}
	}

	// Create the session.
	session := &Session{
		Identifier:               identifier,
		Version:                  version,
		CreationTime:             creationTime,
		CreatingVersionMajor:     mutagen.VersionMajor,
		CreatingVersionMinor:     mutagen.VersionMinor,
		CreatingVersionPatch:     mutagen.VersionPatch,
		Source:                   source,
		Destination:              destination,
		Configuration:            configuration,
		ConfigurationSource:      configurationSource,
		ConfigurationDestination: configurationDestination,
		Name:                     name,
		Labels:                   labels,
		Paused:                   paused,
	}

	// Compute the session path.
	sessionPath, err := pathForSession(session.Identifier)
	if err != nil {
		return nil, fmt.Errorf("unable to compute session path: %w", err)
	}

	// Save the session to disk.
	if err := encoding.MarshalAndSaveProtobuf(sessionPath, session); err != nil {
		return nil, fmt.Errorf("unable to save session: %w", err)
	}

	// Create the controller.
	controller := &controller{
		logger:                         logger,
		sessionPath:                    sessionPath,
		stateLock:                      state.NewTrackingLock(tracker),
		session:                        session,
		mergedSourceConfiguration:      mergedSourceConfiguration,
		mergedDestinationConfiguration: mergedDestinationConfiguration,
		state: &State{
			Session:          session,
			SourceState:      &EndpointState{},
			DestinationState: &EndpointState{},
		},
		reconnect: make(chan struct{}, 1),
	}

	// If the session isn't being created paused, then start a forwarding loop
	// and mark the endpoints as handed off to that loop so that we don't defer
	// their shutdown.
	if !paused {
		ctx, cancel := context.WithCancel(context.Background())
		controller.cancel = cancel
		controller.done = make(chan struct{})
		go controller.run(ctx, sourceEndpoint, destinationEndpoint)
		sourceEndpoint = nil
		destinationEndpoint = nil
	}

	// Success.
	logger.Info("Session initialized")
	return controller, nil
}

// loadSession loads an existing session and creates a corresponding controller.
func loadSession(logger *logging.Logger, tracker *state.Tracker, identifier string) (*controller, error) {
	// Compute the session path.
	sessionPath, err := pathForSession(identifier)
	if err != nil {
		return nil, fmt.Errorf("unable to compute session path: %w", err)
	}

	// Load and validate the session.
	session := &Session{}
	if err := encoding.LoadAndUnmarshalProtobuf(sessionPath, session); err != nil {
		return nil, fmt.Errorf("unable to load session configuration: %w", err)
	}
	if err := session.EnsureValid(); err != nil {
		return nil, fmt.Errorf("invalid session found on disk: %w", err)
	}

	// Create the controller.
	controller := &controller{
		logger:      logger,
		sessionPath: sessionPath,
		stateLock:   state.NewTrackingLock(tracker),
		session:     session,
		mergedSourceConfiguration: MergeConfigurations(
			session.Configuration,
			session.ConfigurationSource,
		),
		mergedDestinationConfiguration: MergeConfigurations(
			session.Configuration,
			session.ConfigurationDestination,
		),
		state: &State{
			Session:          session,
			SourceState:      &EndpointState{},
			DestinationState: &EndpointState{},
		},
		reconnect: make(chan struct{}, 1),
	}

	// If the session isn't marked as paused, start a forwarding loop.
	if !session.Paused {
		ctx, cancel := context.WithCancel(context.Background())
		controller.cancel = cancel
		controller.done = make(chan struct{})
		go controller.run(ctx, nil, nil)
	}

	// Success.
	logger.Info("Session loaded")
	return controller, nil
}

// currentState creates a static snapshot of the current session state.
func (c *controller) currentState() *State {
	// Lock the session state and defer its release. It's very important that we
	// unlock without a notification here, otherwise we'd trigger an infinite
	// cycle of list/notify.
	c.stateLock.Lock()
	defer c.stateLock.UnlockWithoutNotify()

	// Create a static copy of the state.
	return proto.Clone(c.state).(*State)
}

// resume attempts to reconnect and resume the session if it isn't currently
// connected and forwarding.
func (c *controller) resume(ctx context.Context, prompter string) error {
	// Update status.
	prompting.Message(prompter, fmt.Sprintf("Resuming session %s...", c.session.Identifier))

	// Lock the controller's lifecycle and defer its release.
	c.lifecycleLock.Lock()
	defer c.lifecycleLock.Unlock()

	// Don't allow any resume operations if the controller is disabled.
	if c.disabled {
		return errors.New("controller disabled")
	}

	// Perform logging.
	c.logger.Infof("Resuming")

	// Check if there's an existing forwarding loop (i.e. if the session is
	// unpaused).
	if c.cancel != nil {
		// If there is an existing forwarding loop, check if it's already in a
		// state that's considered "forwarding".
		c.stateLock.Lock()
		forwarding := c.state.Status >= Status_ForwardingConnections
		c.stateLock.UnlockWithoutNotify()

		// If we're already forwarding, then the session doesn't need to be
		// marked as unpaused, because it can't be marked as paused if an
		// existing forwarding loop is running (we enforce this invariant as
		// part of the controller's logic). Instead, its remote side is
		// reconnected, without closing its listener, which picks up changes
		// to how the remote is reached (such as a new address in the SSH
		// configuration).
		if forwarding {
			select {
			case c.reconnect <- struct{}{}:
			default:
			}
			return nil
		}

		// Otherwise, cancel the existing forwarding loop and wait for it to
		// finish.
		//
		// There's something of an efficiency race condition here, because the
		// existing loop might succeed in connecting between the time we check
		// and the time we cancel it. That could happen if an auto-reconnect
		// succeeds or even if the loop was already passed connections and it's
		// just hasn't updated its status yet. But the only danger here is
		// basically wasting those connections, and the window is very small.
		c.cancel()
		<-c.done

		// Nil out any lifecycle state.
		c.cancel = nil
		c.done = nil
	}

	// Mark the session as unpaused and save it to disk.
	c.stateLock.Lock()
	c.session.Paused = false
	saveErr := encoding.MarshalAndSaveProtobuf(c.sessionPath, c.session)
	c.stateLock.Unlock()

	// Attempt to connect to source.
	c.stateLock.Lock()
	c.state.Status = Status_ConnectingSource
	c.stateLock.Unlock()
	source, sourceConnectErr := connect(
		ctx,
		c.logger.Sublogger("source"),
		c.session.Source,
		prompter,
		c.session.Identifier,
		c.session.Version,
		c.mergedSourceConfiguration,
		true,
	)
	c.stateLock.Lock()
	c.state.SourceState.Connected = (source != nil)
	c.stateLock.Unlock()

	// Attempt to connect to destination.
	c.stateLock.Lock()
	c.state.Status = Status_ConnectingDestination
	c.stateLock.Unlock()
	destination, destinationConnectErr := connect(
		ctx,
		c.logger.Sublogger("destination"),
		c.session.Destination,
		prompter,
		c.session.Identifier,
		c.session.Version,
		c.mergedDestinationConfiguration,
		false,
	)
	c.stateLock.Lock()
	c.state.DestinationState.Connected = (destination != nil)
	c.stateLock.Unlock()

	// Start the forwarding loop with what we have. Source or destination may
	// have failed to connect (and be nil), but in any case that'll just make
	// the run loop keep trying to connect.
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.done = make(chan struct{})
	go c.run(ctx, source, destination)

	// Report any errors. Since we always want to start a forwarding loop, even
	// on partial or complete failure (since it might be able to auto-reconnect
	// on its own), we wait until the end to report errors.
	if saveErr != nil {
		return fmt.Errorf("unable to save session: %w", saveErr)
	} else if sourceConnectErr != nil {
		return fmt.Errorf("unable to connect to source: %w", sourceConnectErr)
	} else if destinationConnectErr != nil {
		return fmt.Errorf("unable to connect to destination: %w", destinationConnectErr)
	}

	// Success.
	return nil
}

// controllerHaltMode represents the behavior to use when halting a session.
type controllerHaltMode uint8

const (
	// controllerHaltModePause indicates that a session should be halted and
	// marked as paused.
	controllerHaltModePause controllerHaltMode = iota
	// controllerHaltModeShutdown indicates that a session should be halted.
	controllerHaltModeShutdown
	// controllerHaltModeShutdown indicates that a session should be halted and
	// then deleted.
	controllerHaltModeTerminate
)

// description returns a human-readable description of a halt mode.
func (m controllerHaltMode) description() string {
	switch m {
	case controllerHaltModePause:
		return "Pausing"
	case controllerHaltModeShutdown:
		return "Shutting down"
	case controllerHaltModeTerminate:
		return "Terminating"
	default:
		panic("unhandled halt mode")
	}
}

// halt halts the session with the specified behavior.
func (c *controller) halt(_ context.Context, mode controllerHaltMode, prompter string) error {
	// Update status.
	prompting.Message(prompter, fmt.Sprintf("%s session %s...", mode.description(), c.session.Identifier))

	// Lock the controller's lifecycle and defer its release.
	c.lifecycleLock.Lock()
	defer c.lifecycleLock.Unlock()

	// Don't allow any additional halt operations if the controller is disabled,
	// because either this session is being terminated or the service is
	// shutting down, and in either case there is no point in halting.
	if c.disabled {
		return errors.New("controller disabled")
	}

	// Perform logging.
	c.logger.Infof(mode.description())

	// Kill any existing forwarding loop.
	if c.cancel != nil {
		// Cancel the forwarding loop and wait for it to finish.
		c.cancel()
		<-c.done

		// Nil out any lifecycle state.
		c.cancel = nil
		c.done = nil
	}

	// Handle based on the halt mode.
	if mode == controllerHaltModePause {
		// Mark the session as paused and save it.
		c.stateLock.Lock()
		c.session.Paused = true
		saveErr := encoding.MarshalAndSaveProtobuf(c.sessionPath, c.session)
		c.stateLock.Unlock()
		if saveErr != nil {
			return fmt.Errorf("unable to save session: %w", saveErr)
		}
	} else if mode == controllerHaltModeShutdown {
		// Disable the controller.
		c.disabled = true
	} else if mode == controllerHaltModeTerminate {
		// Disable the controller.
		c.disabled = true

		// Wipe the session information from disk.
		sessionRemoveErr := os.Remove(c.sessionPath)
		if sessionRemoveErr != nil {
			return fmt.Errorf("unable to remove session from disk: %w", sessionRemoveErr)
		}
	} else {
		panic("invalid halt mode specified")
	}

	// Success.
	return nil
}
