// user.go finds the name of the user who runs tenter.

package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// userName returns the name of the user with the number given.
func userName(number int) (string, error) {
	// With the C compiler, the standard library looks users up through the C library.
	// That library loads files that a program without shared libraries cannot count on.
	const usersFile = "/etc/passwd"
	users, err := os.ReadFile(usersFile)
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(users)) {
		fields := strings.Split(line, ":")
		if len(fields) > 2 && fields[2] == strconv.Itoa(number) {
			return fields[0], nil
		}
	}
	// A user from a directory service has no line in the file.
	if name := os.Getenv("USER"); name != "" && !strings.ContainsAny(name, ":/\n") {
		return name, nil
	}
	return "", fmt.Errorf("user number %d has no name in %s, and USER does not hold one", number, usersFile)
}
