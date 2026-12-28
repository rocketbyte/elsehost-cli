// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/pflag"

	"github.com/rocketbyte/elsehost-cli/proprietary/pkg/power"
)

// runPower runs "eh power" with arguments, as a new process would.
func runPower(t *testing.T, input string, arguments ...string) (string, error) {
	t.Helper()
	for _, command := range PowerCommand.Commands() {
		command.Flags().VisitAll(func(flag *pflag.Flag) {
			flag.Value.Set(flag.DefValue)
			flag.Changed = false
		})
	}
	var out bytes.Buffer
	PowerCommand.SetArgs(arguments)
	PowerCommand.SetIn(strings.NewReader(input))
	PowerCommand.SetOut(&out)
	PowerCommand.SetErr(&out)
	err := PowerCommand.Execute()
	return out.String(), err
}

func TestPowerSettings(t *testing.T) {
	t.Setenv("MUTAGEN_DATA_DIRECTORY", t.TempDir())
	if out, err := runPower(t, "", "set", "devbox", "--auto-off", "--json"); err == nil || !strings.Contains(out, `"error"`) {
		t.Errorf("auto-off without a command: %s, %v", out, err)
	}
	if out, err := runPower(t, "", "set", "devbox", "--on", "wake", "--off", "sleep", "--auto-on"); err != nil {
		t.Fatalf("set: %s, %v", out, err)
	}
	// What isn't passed stays as it is, and a flag can be turned off again.
	if out, err := runPower(t, "", "set", "devbox", "--auto-on=false", "--auto-off", "--wait", "1m"); err != nil {
		t.Fatalf("set: %s, %v", out, err)
	}
	out, err := runPower(t, "", "list", "--json")
	var list struct{ Servers []jsonPower }
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list.Servers) != 1 {
		t.Fatalf("list: %s, %v", out, err)
	}
	expected := power.Settings{On: "wake", Off: "sleep", AutoOff: true, WaitSeconds: 60}
	if got := list.Servers[0].Settings; err != nil || got != expected {
		t.Errorf("got %+v, expected %+v", got, expected)
	}

	// Standard input replaces everything, and refuses what it doesn't know.
	if out, err := runPower(t, `{"on":"wake"}`, "set", "devbox", "--settings-stdin"); err != nil {
		t.Errorf("set from input: %s, %v", out, err)
	}
	if out, err := runPower(t, `{"command":"wake"}`, "set", "devbox", "--settings-stdin"); err == nil {
		t.Errorf("unknown settings were accepted: %s", out)
	}
	if servers, err := power.Load(); err != nil || servers["devbox"].Settings != (power.Settings{On: "wake"}) {
		t.Errorf("got %+v, %v", servers, err)
	}
	if _, err := runPower(t, "", "set", "local", "--on", "wake"); err == nil {
		t.Error("this computer was accepted as a server")
	}
}
