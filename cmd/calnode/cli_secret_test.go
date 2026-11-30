package main

import (
	"strings"
	"testing"
)

// The new platform secret must never travel via argv (visible in ps / shell
// history): a positional argument is an error, CALNODE_NEW_ENCRYPTION_KEY or a
// stdin line is how it arrives.
func TestResolveNewSecret_argvRejected(t *testing.T) {
	_, err := resolveNewSecret([]string{"the-new-secret"}, strings.NewReader(""),
		func(string) string { return "" })
	if err == nil {
		t.Fatal("positional arg accepted; want an error pointing at CALNODE_NEW_ENCRYPTION_KEY")
	}
	if !strings.Contains(err.Error(), "CALNODE_NEW_ENCRYPTION_KEY") {
		t.Errorf("error = %q, want it to name CALNODE_NEW_ENCRYPTION_KEY", err)
	}
}

func TestResolveNewSecret_fromEnv(t *testing.T) {
	got, err := resolveNewSecret(nil, strings.NewReader(""),
		func(k string) string {
			if k == "CALNODE_NEW_ENCRYPTION_KEY" {
				return "env-secret"
			}
			return ""
		})
	if err != nil || got != "env-secret" {
		t.Errorf("resolveNewSecret = (%q, %v), want (env-secret, nil)", got, err)
	}
}

func TestResolveNewSecret_fromStdin(t *testing.T) {
	got, err := resolveNewSecret(nil, strings.NewReader("typed-secret\n"),
		func(string) string { return "" })
	if err != nil || got != "typed-secret" {
		t.Errorf("resolveNewSecret = (%q, %v), want (typed-secret, nil)", got, err)
	}
}

func TestResolveNewSecret_nothingProvided(t *testing.T) {
	if _, err := resolveNewSecret(nil, strings.NewReader(""),
		func(string) string { return "" }); err == nil {
		t.Error("empty env + empty stdin must error, not silently proceed")
	}
}
