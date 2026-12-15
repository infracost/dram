package collected

import "fmt"

// SchemaVersion is written on every saved report. Raise it when a saved
// report can no longer be read as the current shape.
const SchemaVersion = 4

// CheckSchema refuses a saved file written under another schema version;
// a file saved without one reads as current.
func CheckSchema(what string, v int, rebuild string) error {
	switch {
	case v == 0 || v == SchemaVersion:
		return nil
	case v > SchemaVersion:
		return fmt.Errorf("%s was made by a newer version of dram; update dram, or %s", what, rebuild)
	}
	return fmt.Errorf("%s was made by an older version of dram; %s", what, rebuild)
}
