//go:build lite

package bundle

// obserp Lite (built with -tags lite) always runs the AI harness surface; no setting, env or
// obserp-cli call can turn it back into the full ERP.
var LockedSurfaceMode = "harness"
