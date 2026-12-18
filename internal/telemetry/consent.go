package telemetry

import "strings"

const (
	EnvTelemetry = "DRAM_TELEMETRY"
	// EnvDoNotTrack is the cross-tool standard, not a DRAM_ name: anyone who
	// already sets it to opt out of other tools opts out of this one too.
	EnvDoNotTrack = "DO_NOT_TRACK"
	EnvEndpoint   = "DRAM_TELEMETRY_ENDPOINT"
	// EnvClient names the wrapper that ran dram, such as claude-code.
	EnvClient = "DRAM_CLIENT"
	// EnvSource names where the person found Dram, such as docs. The
	// install command a page shows sets it.
	EnvSource = "DRAM_SOURCE"
	// TestEndpoint refuses connections; test harnesses that run the CLI set
	// EnvEndpoint to it.
	TestEndpoint = "http://127.0.0.1:9"
)

// Prompt is the line setup shows under the question.
const Prompt = "Usage stats only. Your prompts and code stay on your machine."

type Mode int

const (
	Unanswered Mode = iota
	Off
	On
)

// ReasonSetting is a Status decided by the saved setting.
const ReasonSetting = "telemetry"

// Status is whether events are sent, and what decided it.
type Status struct {
	Mode   Mode
	Reason string
}

// Resolve applies the environment over the saved setting; an environment
// opt-out wins.
func Resolve(setting string, getenv func(string) string) Status {
	if v := strings.ToLower(strings.TrimSpace(getenv(EnvDoNotTrack))); v != "" && v != "0" && v != "false" {
		return Status{Mode: Off, Reason: EnvDoNotTrack}
	}
	switch strings.ToLower(strings.TrimSpace(getenv(EnvTelemetry))) {
	case "off", "false", "0", "no":
		return Status{Mode: Off, Reason: EnvTelemetry}
	}
	switch setting {
	case "on":
		return Status{Mode: On, Reason: ReasonSetting}
	case "off":
		return Status{Mode: Off, Reason: ReasonSetting}
	}
	return Status{Mode: Unanswered}
}
