// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"encoding/json"
	"io"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/doctor"
)

// The types in this file define the --json output format. It's a contract
// with the desktop app, so fields may be added but never renamed or removed.

// jsonCheck is one check result.
type jsonCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// jsonReport is the output of "offload doctor --json".
type jsonReport struct {
	Server string      `json:"server"`
	OK     bool        `json:"ok"`
	Checks []jsonCheck `json:"checks"`
}

// jsonForward is one port forward.
type jsonForward struct {
	Name       string `json:"name"`
	Service    string `json:"service,omitempty"`
	LocalPort  uint16 `json:"localPort"`
	RemotePort uint16 `json:"remotePort"`
	URL        string `json:"url,omitempty"`
}

// jsonPlan is the output of "offload up --dry-run --json".
type jsonPlan struct {
	Server          string         `json:"server"`
	Source          string         `json:"source"`
	Strategy        string         `json:"strategy,omitempty"`
	Managed         bool           `json:"managed"`
	ComposeFile     string         `json:"composeFile,omitempty"`
	RemoteDirectory string         `json:"remoteDirectory,omitempty"`
	Ignores         []string       `json:"ignores,omitempty"`
	Forwards        []jsonForward  `json:"forwards"`
	Warnings        []string       `json:"warnings"`
	Running         bool           `json:"running"`
	ProjectFile     string         `json:"projectFile,omitempty"`
	Report          *jsonReport    `json:"report,omitempty"`
	Detection       *jsonDetection `json:"detection,omitempty"`
}

// jsonError is printed instead of other output when a --json command fails.
type jsonError struct {
	Error string `json:"error"`
}

// statusName converts a check status to its JSON name.
func statusName(status doctor.Status) string {
	switch status {
	case doctor.StatusWarning:
		return "warning"
	case doctor.StatusError:
		return "error"
	default:
		return "ok"
	}
}

// toJSONReport converts a doctor report.
func toJSONReport(server string, report *doctor.Report) *jsonReport {
	result := &jsonReport{Server: server, OK: !report.HasErrors(), Checks: []jsonCheck{}}
	for _, check := range report.Results {
		result.Checks = append(result.Checks, jsonCheck{
			Name:   check.Name,
			Status: statusName(check.Status),
			Detail: check.Detail,
			Fix:    check.Fix,
		})
	}
	return result
}

// writeJSON writes a value as indented JSON.
func writeJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

// jsonFailure writes err as a JSON error object and returns a silent error so
// that the process still exits with a failure status.
func jsonFailure(out io.Writer, err error) error {
	writeJSON(out, jsonError{Error: err.Error()})
	return errSilent
}

// errSilent signals failure after the error has already been reported.
var errSilent = silentError{}

// silentError is an error whose message has already been printed.
type silentError struct{}

// Error implements error.
func (silentError) Error() string { return "" }
