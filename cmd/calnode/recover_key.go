package main

import (
	"fmt"
	"os"

	"github.com/calnode/calnode/internal/db"
	"github.com/calnode/calnode/internal/keyvault"
)

// runRecoverKey is invoked as: calnode recover-key
//
// Use this when the platform secret (CALNODE_ENCRYPTION_KEY) has been lost.
// It unwraps the DEK via the recovery keystore entry (which was wrapped under
// CALNODE_RECOVERY_SECRET at first boot) and re-establishes a new primary.
//
// CALNODE_RECOVERY_SECRET must be in the environment; the new secret comes from
// CALNODE_NEW_ENCRYPTION_KEY or the stdin prompt — never argv (see resolveNewSecret).
// After a successful recovery, set CALNODE_ENCRYPTION_KEY to the new secret
// before the next server start.
func runRecoverKey(args []string) {
	newSecret, err := resolveNewSecret(args, os.Stdin, os.Getenv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		fmt.Fprintln(os.Stderr, "usage: calnode recover-key")
		fmt.Fprintln(os.Stderr, "       CALNODE_RECOVERY_SECRET must be set; new secret: CALNODE_NEW_ENCRYPTION_KEY or stdin")
		os.Exit(1)
	}

	recoverySecret := os.Getenv("CALNODE_RECOVERY_SECRET")
	if recoverySecret == "" {
		fmt.Fprintln(os.Stderr, "error: CALNODE_RECOVERY_SECRET is not set")
		os.Exit(1)
	}

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		dbURL = "sqlite://./data/calnode.db"
	}

	database, err := db.Open(dbURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: open database: %v\n", err)
		os.Exit(1)
	}
	defer database.Close()

	if err := keyvault.RecoverPrimary(database, recoverySecret, newSecret); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("recovery complete — set CALNODE_ENCRYPTION_KEY to the new secret before the next server start")
}
