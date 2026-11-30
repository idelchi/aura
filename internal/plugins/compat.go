package plugins

import (
	"fmt"

	"github.com/Masterminds/semver/v3"
)

// IsSDKCompatible checks whether the host SDK version satisfies the plugin's
// requirement within the same minor version. A plugin vendoring SDK 0.0.1 is
// compatible with any host 0.0.x (same minor, patch >= plugin's patch).
//
// Returns nil when pluginVersion is empty (in-repo plugins without a vendored SDK).
func IsSDKCompatible(pluginVersion, hostVersion string) error {
	if pluginVersion == "" {
		return nil
	}

	p, err := semver.NewVersion(pluginVersion)
	if err != nil {
		return fmt.Errorf("invalid plugin SDK version %q: %w", pluginVersion, err)
	}

	v, err := semver.NewVersion(hostVersion)
	if err != nil {
		return fmt.Errorf("invalid host SDK version %q: %w", hostVersion, err)
	}

	if p.Major() != v.Major() || p.Minor() != v.Minor() || v.LessThan(p) {
		return fmt.Errorf("plugin requires SDK %s within the same minor version, host has %s", pluginVersion, hostVersion)
	}

	return nil
}
