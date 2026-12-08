// Package buildinfo carries the version string stamped into the binary at
// link time. Images built by CI pass
// -ldflags "-X github.com/anxuanzi/QuillDNS/internal/buildinfo.Version=..."
// so the console, /api/v1/health and the quilldns_build_info metric report
// the exact build that is running. Local builds keep the "dev" default.
package buildinfo

// Version names the build: a release tag ("v1.2.3"), or the branch and short
// commit of any other build ("main-21afb32").
var Version = "dev"
