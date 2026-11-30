package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/calnode/calnode/internal/db"
	"github.com/calnode/calnode/internal/keyvault"
)

// resolveNewSecret returns the new platform secret for rotate-key / recover-key.
// It is NEVER taken from argv: a secret on the command line is visible in ps and
// lands in shell history. Order of preference: CALNODE_NEW_ENCRYPTION_KEY, then a
// line read from stdin (the operator types or pipes it). A positional argument is
// rejected outright with a pointer at the env var — no deprecated fallback.
func resolveNewSecret(args []string, stdin io.Reader, getenv func(string) string) (string, error) {
	if len(args) > 0 {
		return "", fmt.Errorf("the new secret is not accepted as an argument (it would be visible in ps and shell history); set CALNODE_NEW_ENCRYPTION_KEY, or run with no arguments to type it at the prompt")
	}
	if s := strings.TrimSpace(getenv("CALNODE_NEW_ENCRYPTION_KEY")); s != "" {
		return s, nil
	}
	fmt.Fprint(os.Stderr, "New platform secret: ")
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("read the new secret from stdin: %w (or set CALNODE_NEW_ENCRYPTION_KEY)", err)
	}
	if s := strings.TrimSpace(line); s != "" {
		return s, nil
	}
	return "", fmt.Errorf("no new secret provided — set CALNODE_NEW_ENCRYPTION_KEY or type it at the prompt")
}

// runRotateKey is invoked as: calnode rotate-key
//
// It re-wraps the DEK under the new secret without touching any data columns.
// The current secret is read from CALNODE_ENCRYPTION_KEY (env or .env file);
// the new secret comes from CALNODE_NEW_ENCRYPTION_KEY or the stdin prompt.
// After a successful rotation, update CALNODE_ENCRYPTION_KEY to the new secret
// before the next server start.
func runRotateKey(args []string) {
	newSecret, err := resolveNewSecret(args, os.Stdin, os.Getenv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		fmt.Fprintln(os.Stderr, "usage: calnode rotate-key")
		fmt.Fprintln(os.Stderr, "       old secret: CALNODE_ENCRYPTION_KEY · new secret: CALNODE_NEW_ENCRYPTION_KEY or stdin")
		os.Exit(1)
	}

	oldSecret := os.Getenv("CALNODE_ENCRYPTION_KEY")
	if oldSecret == "" {
		fmt.Fprintln(os.Stderr, "error: CALNODE_ENCRYPTION_KEY is not set")
		os.Exit(1)
	}
	if oldSecret == newSecret {
		fmt.Fprintln(os.Stderr, "error: new secret is identical to the current one")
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

	if err := keyvault.RotatePrimary(database, oldSecret, newSecret); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("key rotated — update CALNODE_ENCRYPTION_KEY to the new secret before the next server start")
}
