// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/rocketbyte/offload-runtime/cmd/offload/daemon"
	"github.com/rocketbyte/offload-runtime/pkg/grpcutil"
	"github.com/rocketbyte/offload-runtime/pkg/selection"
	forwardingsvc "github.com/rocketbyte/offload-runtime/pkg/service/forwarding"
	promptingsvc "github.com/rocketbyte/offload-runtime/pkg/service/prompting"
	synchronizationsvc "github.com/rocketbyte/offload-runtime/pkg/service/synchronization"
	"github.com/rocketbyte/offload-runtime/pkg/url"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/remote"
)

var reconnectConfiguration struct {
	json bool
}

// jsonReconnect is the output of "offload reconnect --json".
type jsonReconnect struct {
	Server   string `json:"server"`
	Forwards int    `json:"forwards"`
	Syncs    int    `json:"syncs"`
}

// quietPrompter discards messages and refuses prompts.
type quietPrompter struct{}

func (quietPrompter) Message(string) error { return nil }
func (quietPrompter) Prompt(string) (string, error) {
	return "", errors.New("reconnecting can't ask for input")
}

// reaches reports whether a URL reaches the server over SSH.
func reaches(u *url.URL, server string) bool {
	return u != nil && u.Protocol == url.Protocol_SSH && (u.Host == server || u.User+"@"+u.Host == server)
}

// Reconnect reconnects every session that reaches the server over SSH, so that
// they use how the server is reached now (such as after its SSH configuration
// changes). Forwarded ports stay open: each one connects to the server again
// before letting go of its old connection, so connections already open finish
// on it. File syncs pick up where they were. It returns how many port forwards
// and syncs were reconnected.
func Reconnect(ctx context.Context, server string) (int, int, error) {
	connection, err := daemon.Connect(true, true)
	if err != nil {
		return 0, 0, fmt.Errorf("unable to connect to the Offload daemon: %w", err)
	}
	defer connection.Close()
	all := &selection.Selection{All: true}

	// Resuming needs a prompter. Reconnecting can't ask for anything (such as
	// a password), as it runs unattended, so prompts fail.
	promptingCtx, promptingCancel := context.WithCancel(ctx)
	defer promptingCancel()
	prompter, _, err := promptingsvc.Host(promptingCtx, promptingsvc.NewPromptingClient(connection), quietPrompter{}, false)
	if err != nil {
		return 0, 0, fmt.Errorf("unable to start prompting: %w", err)
	}

	// Port forwards reconnect when they're resumed while forwarding.
	forwarding := forwardingsvc.NewForwardingClient(connection)
	forwards, err := forwarding.List(ctx, &forwardingsvc.ListRequest{Selection: all})
	if err != nil {
		return 0, 0, grpcutil.PeelAwayRPCErrorLayer(err)
	}
	var forwardIDs []string
	for _, state := range forwards.SessionStates {
		session := state.GetSession()
		if !session.GetPaused() && (reaches(session.GetSource(), server) || reaches(session.GetDestination(), server)) {
			forwardIDs = append(forwardIDs, session.Identifier)
		}
	}
	if len(forwardIDs) > 0 {
		if _, err := forwarding.Resume(ctx, &forwardingsvc.ResumeRequest{
			Prompter:  prompter,
			Selection: &selection.Selection{Specifications: forwardIDs},
		}); err != nil {
			return 0, 0, fmt.Errorf("unable to reconnect port forwards: %w", grpcutil.PeelAwayRPCErrorLayer(err))
		}
	}

	// Syncs reconnect by pausing and resuming, which keeps their state.
	synchronization := synchronizationsvc.NewSynchronizationClient(connection)
	syncs, err := synchronization.List(ctx, &synchronizationsvc.ListRequest{Selection: all})
	if err != nil {
		return len(forwardIDs), 0, grpcutil.PeelAwayRPCErrorLayer(err)
	}
	var syncIDs []string
	for _, state := range syncs.SessionStates {
		session := state.GetSession()
		if !session.GetPaused() && (reaches(session.GetAlpha(), server) || reaches(session.GetBeta(), server)) {
			syncIDs = append(syncIDs, session.Identifier)
		}
	}
	if len(syncIDs) > 0 {
		chosen := &selection.Selection{Specifications: syncIDs}
		if _, err := synchronization.Pause(ctx, &synchronizationsvc.PauseRequest{Prompter: prompter, Selection: chosen}); err != nil {
			return len(forwardIDs), 0, fmt.Errorf("unable to reconnect file syncs: %w", grpcutil.PeelAwayRPCErrorLayer(err))
		}
		if _, err := synchronization.Resume(ctx, &synchronizationsvc.ResumeRequest{Prompter: prompter, Selection: chosen}); err != nil {
			return len(forwardIDs), 0, fmt.Errorf("unable to resume file syncs: %w", grpcutil.PeelAwayRPCErrorLayer(err))
		}
	}
	return len(forwardIDs), len(syncIDs), nil
}

// reconnectMain reconnects the sessions that reach a server.
func reconnectMain(command *cobra.Command, arguments []string) error {
	out := command.OutOrStdout()
	server := arguments[0]
	if server == "" {
		return errors.New("specify the server")
	}
	// Projects on this computer don't connect to anything.
	if remote.IsLocal(server) {
		err := errors.New("projects on this computer don't connect over SSH, so there's nothing to reconnect")
		if reconnectConfiguration.json {
			command.SilenceErrors = true
			return jsonFailure(out, err)
		}
		return err
	}
	forwards, syncs, err := Reconnect(command.Context(), server)
	if reconnectConfiguration.json {
		if err != nil {
			command.SilenceErrors = true
			return jsonFailure(out, err)
		}
		return writeJSON(out, &jsonReconnect{Server: server, Forwards: forwards, Syncs: syncs})
	}
	if err != nil {
		return err
	}
	if forwards == 0 && syncs == 0 {
		fmt.Fprintf(out, "Nothing runs on %s.\n", server)
		return nil
	}
	fmt.Fprintf(out, "%s Reconnected to %s: %d forwarded ports and %d file syncs. Forwarded ports stayed open.\n", okMark, server, forwards, syncs)
	return nil
}

// ReconnectCommand reconnects the projects that run on a server.
var ReconnectCommand = &cobra.Command{
	Use:   "reconnect <server>",
	Short: "Reconnect to a server, such as after its SSH configuration changes",
	Long: `Reconnect every project that runs on a server, so that they reach it the way
your SSH configuration says now: for example, after you point its SSH alias at
its address on your local network instead of over the internet.

Forwarded ports stay open while they reconnect. Each one connects again before
letting go of its old connection, so connections that are already open (such
as a dev server's live reload) finish on the old one. File syncs pick up where
they were.`,
	Example:      `  offload reconnect devbox`,
	Args:         cobra.ExactArgs(1),
	RunE:         reconnectMain,
	SilenceUsage: true,
}

func init() {
	ReconnectCommand.Flags().BoolVar(&reconnectConfiguration.json, "json", false, "Print machine-readable output")
}
