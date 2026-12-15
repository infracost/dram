package collected

// PluginInstallResult is what plugin install did.
type PluginInstallResult struct {
	Action              PluginAction `json:"action"`
	Bundle              string       `json:"bundle"`
	Disabled            bool         `json:"disabled,omitempty"`
	PreviousVersion     string       `json:"previous_version,omitempty"`
	ReplacedMarketplace string       `json:"replaced_marketplace,omitempty"`
	Version             string       `json:"version"`
}

// PluginAction is whether plugin install installed, updated or kept the plugin.
type PluginAction string

const (
	PluginInstalled PluginAction = "installed"
	PluginUpdated   PluginAction = "updated"
	PluginCurrent   PluginAction = "current"
)
