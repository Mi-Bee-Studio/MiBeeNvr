package resource

// Tier sources reported by BuildReport.
const (
	SourceEnv    = "env"
	SourceConfig = "config"
	SourceAuto   = "auto"
)

// ForcedTier resolves an explicitly configured tier. The environment wins over
// the config file so CI, low-memory simulations and a temporary
// NVR_RESOURCE_TIER=conservative override never need a yaml edit; an invalid
// value is ignored rather than silently downgrading the host.
func ForcedTier(envValue, cfgValue string) (Tier, string) {
	if t, ok := TierFromString(envValue); ok {
		return t, SourceEnv
	}
	if t, ok := TierFromString(cfgValue); ok {
		return t, SourceConfig
	}
	return "", SourceAuto
}

// Report is the read-only snapshot served by GET /api/system/resources: which
// row of the budget table is active, why, and the host numbers behind it.
type Report struct {
	Tier   string `json:"tier"`
	Source string `json:"source"`
	Budget Budget `json:"budget"`
	Probe  Probe  `json:"probe"`
}

// BuildReport resolves the tier from the environment, the config file or the
// live probe (in that order) and returns the plan with its provenance.
func BuildReport(p Probe, envValue, cfgValue string) Report {
	t, src := ForcedTier(envValue, cfgValue)
	if !t.Valid() {
		t, src = Classify(p), SourceAuto
	}
	return Report{Tier: string(t), Source: src, Budget: Plan(p, Overrides{Tier: t}), Probe: p}
}
