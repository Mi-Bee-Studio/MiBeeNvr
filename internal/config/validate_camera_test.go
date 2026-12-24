package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)


func TestValidatePatrolConfig(t *testing.T) {
	ok := &PatrolConfig{Enabled: true, Steps: []PatrolStep{{PresetToken: "7", DwellSec: 10}}, Schedule: "07:00-22:00"}
	require.NoError(t, ValidatePatrolConfig("cam-1", ok))

	overnight := &PatrolConfig{Enabled: true, Steps: []PatrolStep{{PresetToken: "7"}}, Schedule: "22:00-06:00"}
	require.NoError(t, ValidatePatrolConfig("cam-1", overnight))

	badMode := *ok
	badMode.Mode = "sometimes"
	require.Error(t, ValidatePatrolConfig("cam-1", &badMode))

	noSteps := &PatrolConfig{Enabled: true}
	require.Error(t, ValidatePatrolConfig("cam-1", noSteps), "enabled without steps must be rejected")

	dwell := &PatrolConfig{Enabled: true, Steps: []PatrolStep{{PresetToken: "7", DwellSec: 1}}}
	require.Error(t, ValidatePatrolConfig("cam-1", dwell))

	badSchedule := &PatrolConfig{Enabled: true, Steps: []PatrolStep{{PresetToken: "7"}}, Schedule: "7am-9am"}
	require.Error(t, ValidatePatrolConfig("cam-1", badSchedule))

	empty := &PatrolConfig{}
	require.NoError(t, ValidatePatrolConfig("cam-1", empty), "an empty (disabled) block is a no-op")
}
