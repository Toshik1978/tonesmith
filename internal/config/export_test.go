package config

// LoadEnviron is [Load] from environ, "NAME=value" entries as os.Environ gives them, instead of the environment of the
// process, so that the tests of the package run in parallel.
func LoadEnviron(environ []string) (Config, error) { return load(environ) }
