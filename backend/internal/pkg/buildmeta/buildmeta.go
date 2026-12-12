// Package buildmeta records SUB6 distribution and reviewed upstream provenance.
package buildmeta

const (
	Distribution          = "SUB6"
	UpstreamVersion       = "0.2.29"
	UpstreamCommit        = "b0d97176144fddc6e860a011bb43e10397650165"
	UpstreamReleaseCommit = UpstreamCommit

	// Plugins target the retained Ranxi host API independently of the Wei-Shaw source release.
	PluginHostVersion = "2.21.3"
)

// Revision and BuiltAt are initialized by the executable before serving requests.
var Revision = "unknown"
var BuiltAt = "unknown"

type Info struct {
	Distribution          string `json:"distribution"`
	UpstreamVersion       string `json:"upstream_version"`
	UpstreamCommit        string `json:"upstream_commit"`
	UpstreamReleaseCommit string `json:"upstream_release_commit"`
	BuildCommit           string `json:"build_commit"`
	BuiltAt               string `json:"built_at"`
}

func Current() Info {
	return Info{Distribution, UpstreamVersion, UpstreamCommit, UpstreamReleaseCommit, Revision, BuiltAt}
}
