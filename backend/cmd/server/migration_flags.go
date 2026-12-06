package main

import "errors"

func validateMigrationFlags(apply, check, setup, version bool, migrateMihomo, checkMihomo string, args []string) error {
	if !apply && !check {
		return nil
	}
	if apply && check {
		return errors.New("-migrate-only and -check-migrations are mutually exclusive")
	}
	if setup || version || migrateMihomo != "" || checkMihomo != "" || len(args) != 0 {
		return errors.New("migration commands cannot be combined with setup, version, Mihomo commands or positional arguments")
	}
	return nil
}
