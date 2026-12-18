package collected

// PluginInstallResult is what installing the Claude Code plugin did.
type PluginInstallResult struct {
	Action              PluginAction `json:"action"`
	Bundle              string       `json:"bundle"`
	Disabled            bool         `json:"disabled,omitempty"`
	PreviousVersion     string       `json:"previous_version,omitempty"`
	ReplacedMarketplace string       `json:"replaced_marketplace,omitempty"`
	Version             string       `json:"version"`
}

// PluginAction is whether the plugin was installed, updated or kept.
type PluginAction string

const (
	PluginInstalled PluginAction = "installed"
	PluginUpdated   PluginAction = "updated"
	PluginCurrent   PluginAction = "current"
)
