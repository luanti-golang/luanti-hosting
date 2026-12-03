package core

import "regexp"

var nameRegex = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

// ValidateName checks a user name: 1-64 chars of a-z, A-Z, 0-9, '_', '.', '-'.
func ValidateName(name string) bool {
	return nameRegex.MatchString(name)
}
