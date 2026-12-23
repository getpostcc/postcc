package main

import (
	"errors"
	"strings"
)

// PostCC: the public data deletion page promises that a person can write in
// and have their account deleted for them. delete-account is how the operator
// keeps that promise without the person's password.
type deleteAccountCommand struct {
	email string
	// confirmed is false for the preview: the command then only reports what
	// the deletion would remove.
	confirmed bool
}

func parseDeleteAccountCommand(args []string) (*deleteAccountCommand, error) {
	command := &deleteAccountCommand{}
	for index := 0; index < len(args); index++ {
		switch args[index] {
		case "--email":
			index++
			if index >= len(args) {
				return nil, errors.New("delete-account requires --email <address>")
			}
			command.email = strings.TrimSpace(args[index])
		case "--yes":
			command.confirmed = true
		default:
			return nil, errors.New("delete-account takes --email <address> and --yes")
		}
	}
	if command.email == "" {
		return nil, errors.New("delete-account requires --email <address>")
	}
	return command, nil
}
