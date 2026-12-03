package config

import (
	"fmt"
	"strings"
)

// ResourcesConfig pins the resource tier (#1221/#1230). Empty means auto-detect
// from the host; NVR_RESOURCE_TIER still wins over this value so CI and
// low-memory simulations can override a host without editing its yaml.
type ResourcesConfig struct {
	Tier string `yaml:"tier"` // tiny|small|normal|large
}

// Validate rejects unknown tier names at load time instead of silently
// classifying the host and surprising the operator with different budgets.
func (r ResourcesConfig) Validate() error {
	switch strings.ToLower(strings.TrimSpace(r.Tier)) {
	case "", "tiny", "small", "normal", "large":
		return nil
	default:
		return fmt.Errorf("resources.tier %q is not one of tiny|small|normal|large", r.Tier)
	}
}
