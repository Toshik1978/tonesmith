package main

import (
	"errors"
	"fmt"
	"io/fs"

	"github.com/joho/godotenv"
)

// needsSettings is the annotation of a command that runs with the configuration: the root loads it before the command
// runs, and help, a usage error and every other command read nothing.
const needsSettings = "tonesmith/needs-settings"

// loadDotenv adds the settings of the file at dotenv to the environment of the process. The file is optional, it is how
// a developer keeps the settings of the development service, and a variable of the process wins over it, also an empty
// one, so that a variable set for a single run or by a container always counts.
//
// A file that is missing is normal. A file that cannot be read, or that is not made of NAME=value lines, is an error
// that names the file and quotes nothing from it: it may hold secrets, and a service that started without part of its
// settings would be worse than one that does not start.
func loadDotenv(dotenv string) error {
	err := godotenv.Load(dotenv)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	// Opening and reading fail with a path error. The other errors are those of parsing, which quote the line that
	// does not parse, so they are dropped.
	if _, ok := errors.AsType[*fs.PathError](err); ok {
		return fmt.Errorf("the file %s cannot be read: %w", dotenv, err)
	}

	return fmt.Errorf("the file %s is not valid: it must hold NAME=value lines", dotenv)
}
