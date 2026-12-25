package releasecompat

// The data formats and one-way features this build understands. They are
// compiled into the binary so every release can check, without any network or
// signature, whether it can run against a database that newer releases have
// used. Release publication copies them into the compatibility artifact.
//
// When a release can read a new stored representation, add a readable
// capability. When it writes one, add a writable capability. If older releases
// cannot read what a feature writes, declare a FeatureActivation: writing that
// representation must then call database.RequireFeatureActivation, and the
// Super Admin confirms the activation, which removes older releases from the
// rollback targets. Keep every list sorted and unique.
var (
	ReadableDataCapabilities = []string{}
	WritableDataCapabilities = []string{}
	AllowedFeatures          = []string{}
	FeatureActivations       = []FeatureActivation{}
)
