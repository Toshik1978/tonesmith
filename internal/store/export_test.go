package store

// CheckServerVersion lets the tests ask about versions of PostgreSQL that they do not run on.
func CheckServerVersion(version string) error { return checkServerVersion(version) }
