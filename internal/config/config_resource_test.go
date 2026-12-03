package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResourcesTierValidation(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"", "tiny", "small", "normal", "large", "Tiny"} {
		assert.NoError(t, ResourcesConfig{Tier: ok}.Validate(), "accepts %q", ok)
	}
	err := ResourcesConfig{Tier: "huge"}.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "resources.tier")
}

func TestConfigValidationRejectsBadTier(t *testing.T) {
	t.Parallel()
	cfg := &Config{Resources: ResourcesConfig{Tier: "gigantic"}}
	require.Error(t, validateConfigDetails(cfg))
}
