// Package applephotos provides the bundled user guide. Import photos,
// exporter and mac directly for library access, exports and Photos.app.
package applephotos

import _ "embed"

//go:embed README.md
var manual string

// Manual returns the command-line reference bundled at build time.
func Manual() string { return manual }
