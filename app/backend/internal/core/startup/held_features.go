package startup

import (
	"sync"
)

// The held-back features, by switch name.
const (
	SeerrAPI      = "seerr_api"
	AIApps        = "ai_apps"         // AI connector (MCP) and AI keys
	RowTitleStats = "row_title_stats" // Explore row titles statistics (owner table)
	GoBack        = "go_back"         // Go back to the previous version steps
	ProcessFiles  = "process_files"   // A plugin changes new files after import
	PluginLists   = "plugin_lists"    // Outside lists read by a plugin
)

// Register adds the held-back feature names to the registry. The program
// wiring calls it once; calling it again does nothing.
func RegisterHeldFeatures() {
	registerOnce.Do(func() {
		for _, n := range []string{SeerrAPI, AIApps, RowTitleStats, GoBack, ProcessFiles, PluginLists} {
			RegisterFeature(n)
		}
	})
}

var registerOnce sync.Once
