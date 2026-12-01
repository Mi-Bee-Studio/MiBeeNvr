package config

// SetupConfig tracks first-run wizard completion (#1231). Default false so a
// fresh install shows the wizard; "skip" also marks it done, because a user
// who skipped does not want it to reappear on every login.
type SetupConfig struct {
	Completed bool `yaml:"completed"`
}
