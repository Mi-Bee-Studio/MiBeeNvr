package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEffectiveUsersLegacySynthesis(t *testing.T) {
	t.Parallel()
	cfg := AuthConfig{Username: "admin", PasswordHash: "hash"}
	users := cfg.EffectiveUsers()
	require.Len(t, users, 1)
	assert.Equal(t, "admin", users[0].Username)
	assert.Equal(t, RoleAdmin, users[0].Role)
}

func TestEffectiveUsersConfiguredRoles(t *testing.T) {
	t.Parallel()
	cfg := AuthConfig{
		Username: "legacy", PasswordHash: "legacy-hash",
		Users: []AuthUser{
			{Username: "admin", PasswordHash: "h1", Role: "admin"},
			{Username: "family", PasswordHash: "h2", Role: "Viewer"},
			{Username: "ops", PasswordHash: "h3", Role: ""},
		},
	}
	users := cfg.EffectiveUsers()
	require.Len(t, users, 3)
	assert.Equal(t, RoleAdmin, users[0].Role)
	assert.Equal(t, RoleViewer, users[1].Role, "roles are normalised")
	assert.Equal(t, RoleAdmin, users[2].Role, "empty role defaults to admin")
}

func TestEffectiveUsersEmpty(t *testing.T) {
	t.Parallel()
	assert.Empty(t, AuthConfig{}.EffectiveUsers())
}
